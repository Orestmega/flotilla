package controller

import (
	"context"
	"log/slog"
	"sort"
	"strconv"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/events"
	"github.com/Orestmega/flotilla/pkg/store"
)

// DeploymentController rolls out pod templates by managing replica sets:
// one replica set per template revision. A rolling update scales the new
// replica set up and the old ones down while respecting maxSurge and
// maxUnavailable.
type DeploymentController struct {
	Store    store.Store
	Recorder *events.Recorder
	Log      *slog.Logger
}

// Run starts the reconcile loop.
func (c *DeploymentController) Run(ctx context.Context) {
	RunLoop(ctx, c.Store, []string{api.KindDeployment, api.KindReplicaSet}, 10*time.Second, c.ReconcileAll)
}

// ReconcileAll reconciles every deployment once.
func (c *DeploymentController) ReconcileAll(ctx context.Context) {
	deps, err := store.List[api.Deployment](c.Store)
	if err != nil {
		c.Log.Error("list deployments", "err", err)
		return
	}
	rss, err := store.List[api.ReplicaSet](c.Store)
	if err != nil {
		c.Log.Error("list replicasets", "err", err)
		return
	}
	byOwner := map[string][]*api.ReplicaSet{}
	for _, rs := range rss {
		if ref := rs.Metadata.Owner(api.KindDeployment); ref != nil {
			byOwner[ref.UID] = append(byOwner[ref.UID], rs)
		}
	}
	var podCount map[string]int // lazily computed, only needed for Recreate
	for _, d := range deps {
		if ctx.Err() != nil {
			return
		}
		if d.Spec.Strategy.Type == api.RecreateStrategy && podCount == nil {
			podCount = c.podsPerReplicaSet()
		}
		logErr(c.Log, "reconcile deployment", c.reconcile(d, byOwner[d.Metadata.UID], podCount), "deployment", d.Metadata.Name)
	}
}

func (c *DeploymentController) podsPerReplicaSet() map[string]int {
	out := map[string]int{}
	pods, err := store.List[api.Pod](c.Store)
	if err != nil {
		return out
	}
	for _, p := range pods {
		if ref := p.Metadata.Owner(api.KindReplicaSet); ref != nil && !p.IsTerminal() {
			out[ref.UID]++
		}
	}
	return out
}

func (c *DeploymentController) reconcile(d *api.Deployment, rss []*api.ReplicaSet, podCount map[string]int) error {
	if waitsForCommit(d) {
		return nil
	}
	hash := api.TemplateHash(&d.Spec.Template)
	var newRS *api.ReplicaSet
	var olds []*api.ReplicaSet
	var maxRev int64
	for _, rs := range rss {
		maxRev = max(maxRev, api.Revision(rs))
		if rs.Metadata.Labels[api.LabelPodTemplateHash] == hash {
			newRS = rs
		} else {
			olds = append(olds, rs)
		}
	}
	sort.Slice(olds, func(i, j int) bool { return api.Revision(olds[i]) < api.Revision(olds[j]) })

	var err error
	switch {
	case newRS == nil:
		if newRS, err = c.createReplicaSet(d, hash, maxRev+1); err != nil {
			return err
		}
	case api.Revision(newRS) < maxRev:
		// The template was rolled back to an older revision: that replica
		// set becomes the newest revision again.
		if newRS, err = c.setRevision(newRS, maxRev+1, d); err != nil {
			return err
		}
	}

	if d.Spec.Strategy.Type == api.RecreateStrategy {
		err = c.recreate(d, newRS, olds, podCount)
	} else {
		err = c.rollingUpdate(d, newRS, olds)
	}
	if err != nil {
		return err
	}
	c.cleanupHistory(d, olds)
	return c.syncStatus(d, newRS, olds)
}

// rollingUpdate performs one step of a rolling update.
func (c *DeploymentController) rollingUpdate(d *api.Deployment, newRS *api.ReplicaSet, olds []*api.ReplicaSet) error {
	desired := d.DesiredReplicas()
	maxSurge, maxUnavailable := api.RollingParams(d)
	all := append([]*api.ReplicaSet{newRS}, olds...)

	// 1. Scale up the new replica set as far as maxSurge allows.
	switch {
	case newRS.Spec.Replicas < desired:
		allowed := desired + maxSurge - specReplicas(all)
		if allowed > 0 {
			if err := c.scale(d, newRS, min(desired, newRS.Spec.Replicas+allowed)); err != nil {
				return err
			}
		}
	case newRS.Spec.Replicas > desired:
		if err := c.scale(d, newRS, desired); err != nil {
			return err
		}
	}

	if specReplicas(olds) == 0 {
		return nil
	}

	// 2. Scale down old replica sets without dropping below minAvailable.
	minAvailable := desired - maxUnavailable
	newUnavailable := max(0, newRS.Spec.Replicas-newRS.Status.ReadyReplicas)
	maxScaleDown := specReplicas(all) - minAvailable - newUnavailable
	if maxScaleDown <= 0 {
		return nil
	}

	// 2a. Unhealthy old pods can go first: removing them does not reduce availability.
	for _, rs := range olds {
		if maxScaleDown <= 0 {
			break
		}
		unhealthy := rs.Spec.Replicas - rs.Status.ReadyReplicas
		if unhealthy <= 0 {
			continue
		}
		n := min(unhealthy, maxScaleDown)
		if err := c.scale(d, rs, rs.Spec.Replicas-n); err != nil {
			return err
		}
		maxScaleDown -= n
	}

	// 2b. Healthy old pods, bounded by the number of ready pods above minAvailable.
	canScaleDown := min(maxScaleDown, readyReplicas(all)-minAvailable)
	for _, rs := range olds {
		if canScaleDown <= 0 {
			break
		}
		if rs.Spec.Replicas == 0 {
			continue
		}
		n := min(rs.Spec.Replicas, canScaleDown)
		if err := c.scale(d, rs, rs.Spec.Replicas-n); err != nil {
			return err
		}
		canScaleDown -= n
	}
	return nil
}

// recreate kills all old pods before starting new ones.
func (c *DeploymentController) recreate(d *api.Deployment, newRS *api.ReplicaSet, olds []*api.ReplicaSet, podCount map[string]int) error {
	oldPods := 0
	for _, rs := range olds {
		if rs.Spec.Replicas > 0 {
			if err := c.scale(d, rs, 0); err != nil {
				return err
			}
		}
		oldPods += podCount[rs.Metadata.UID]
	}
	if oldPods > 0 {
		return nil // wait until every old process is gone
	}
	if newRS.Spec.Replicas != d.DesiredReplicas() {
		return c.scale(d, newRS, d.DesiredReplicas())
	}
	return nil
}

func (c *DeploymentController) createReplicaSet(d *api.Deployment, hash string, revision int64) (*api.ReplicaSet, error) {
	tmpl := api.DeepCopy(&d.Spec.Template)
	tmpl.Metadata.Labels = api.CopyMap(tmpl.Metadata.Labels)
	tmpl.Metadata.Labels[api.LabelPodTemplateHash] = hash
	if p := api.ProjectOf(&d.Metadata); p != "" {
		tmpl.Metadata.Labels[api.LabelProject] = p
	}
	selector := api.CopyMap(d.Spec.Selector)
	selector[api.LabelPodTemplateHash] = hash

	annotations := map[string]string{api.AnnotationRevision: strconv.FormatInt(revision, 10)}
	if cause := d.Metadata.Annotations[api.AnnotationChangeCause]; cause != "" {
		annotations[api.AnnotationChangeCause] = cause
	}
	rs := &api.ReplicaSet{
		Metadata: api.ObjectMeta{
			Name:            d.Metadata.Name + "-" + hash,
			Labels:          tmpl.Metadata.Labels,
			Annotations:     annotations,
			OwnerReferences: []api.OwnerReference{{Kind: api.KindDeployment, Name: d.Metadata.Name, UID: d.Metadata.UID}},
		},
		Spec: api.ReplicaSetSpec{Replicas: 0, Selector: selector, Template: *tmpl},
	}
	api.SetDefaults(rs)
	if err := c.Store.Create(rs); err != nil {
		return nil, err
	}
	c.Recorder.Eventf(api.KindDeployment, d.Metadata.Name, api.EventNormal, "NewReplicaSet",
		"Created replica set %s (revision %d)", rs.Metadata.Name, revision)
	return rs, nil
}

func (c *DeploymentController) setRevision(rs *api.ReplicaSet, revision int64, d *api.Deployment) (*api.ReplicaSet, error) {
	updated, err := store.Mutate[api.ReplicaSet](c.Store, rs.Metadata.Name, func(cur *api.ReplicaSet) error {
		cur.Metadata.Annotations = api.CopyMap(cur.Metadata.Annotations)
		cur.Metadata.Annotations[api.AnnotationRevision] = strconv.FormatInt(revision, 10)
		if cause := d.Metadata.Annotations[api.AnnotationChangeCause]; cause != "" {
			cur.Metadata.Annotations[api.AnnotationChangeCause] = cause
		}
		return nil
	})
	return updated, err
}

// scale sets spec.replicas of a replica set and updates the local copy.
func (c *DeploymentController) scale(d *api.Deployment, rs *api.ReplicaSet, replicas int) error {
	if rs.Spec.Replicas == replicas {
		return nil
	}
	from := rs.Spec.Replicas
	updated, err := store.Mutate[api.ReplicaSet](c.Store, rs.Metadata.Name, func(cur *api.ReplicaSet) error {
		if cur.Spec.Replicas == replicas {
			return store.ErrNoChange
		}
		cur.Spec.Replicas = replicas
		cur.Metadata.Generation++
		return nil
	})
	if err != nil {
		return err
	}
	*rs = *updated
	verb := "up"
	if replicas < from {
		verb = "down"
	}
	c.Recorder.Eventf(api.KindDeployment, d.Metadata.Name, api.EventNormal, "ScalingReplicaSet",
		"Scaled %s replica set %s from %d to %d", verb, rs.Metadata.Name, from, replicas)
	return nil
}

// cleanupHistory deletes the oldest inactive replica sets beyond revisionHistoryLimit.
func (c *DeploymentController) cleanupHistory(d *api.Deployment, olds []*api.ReplicaSet) {
	limit := api.DefaultRevisionHistoryLimit
	if d.Spec.RevisionHistoryLimit != nil {
		limit = *d.Spec.RevisionHistoryLimit
	}
	var inactive []*api.ReplicaSet
	for _, rs := range olds { // already sorted by revision
		if rs.Spec.Replicas == 0 && rs.Status.Replicas == 0 {
			inactive = append(inactive, rs)
		}
	}
	for i := 0; i < len(inactive)-limit; i++ {
		if err := store.IgnoreNotFound(c.Store.Delete(api.KindReplicaSet, inactive[i].Metadata.Name)); err != nil {
			c.Log.Warn("delete old replicaset", "replicaset", inactive[i].Metadata.Name, "err", err)
		}
	}
}

func (c *DeploymentController) syncStatus(d *api.Deployment, newRS *api.ReplicaSet, olds []*api.ReplicaSet) error {
	all := append([]*api.ReplicaSet{newRS}, olds...)
	desired := d.DesiredReplicas()
	st := api.DeploymentStatus{
		ObservedGeneration: d.Metadata.Generation,
		Revision:           api.Revision(newRS),
		AvailableRevision:  d.Status.AvailableRevision,
		UpdatedReplicas:    newRS.Status.Replicas,
		GitError:           d.Status.GitError,
	}
	for _, rs := range all {
		st.Replicas += rs.Status.Replicas
		st.ReadyReplicas += rs.Status.ReadyReplicas
	}
	st.UnavailableReplicas = max(0, desired-st.ReadyReplicas)
	st.Phase = "Progressing"
	if st.UpdatedReplicas == desired && st.Replicas == desired && st.ReadyReplicas == desired {
		st.Phase = "Complete"
		if desired > 0 {
			st.AvailableRevision = st.Revision
		}
	}
	if st == d.Status {
		return nil
	}
	// Once per revision: an app that has crashed and runs again, or was only
	// scaled, has not been rolled out again. Nor is it news if it was complete
	// already, but the status did not say so (it comes from flotilla 0.1).
	rolledOut := st.AvailableRevision != d.Status.AvailableRevision && d.Status.Phase != "Complete"
	_, err := store.Mutate[api.Deployment](c.Store, d.Metadata.Name, func(cur *api.Deployment) error {
		if cur.Metadata.UID != d.Metadata.UID {
			return store.ErrNoChange
		}
		st.GitError = cur.Status.GitError // the Git controller may have changed it just now
		cur.Status = st
		return nil
	})
	if err == nil && rolledOut {
		c.Recorder.Eventf(api.KindDeployment, d.Metadata.Name, api.EventNormal, "RolloutComplete",
			"Revision %d is available (%d/%d ready)", st.Revision, st.ReadyReplicas, desired)
	}
	return store.IgnoreNotFound(err)
}

func specReplicas(rss []*api.ReplicaSet) int {
	n := 0
	for _, rs := range rss {
		n += rs.Spec.Replicas
	}
	return n
}

func readyReplicas(rss []*api.ReplicaSet) int {
	n := 0
	for _, rs := range rss {
		n += rs.Status.ReadyReplicas
	}
	return n
}
