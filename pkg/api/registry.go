package api

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ResourceInfo describes a resource type served by the API.
type ResourceInfo struct {
	Kind    string
	Plural  string
	Aliases []string
	New     func() Object
}

// Resources lists every resource type served under /api/v1.
var Resources = []ResourceInfo{
	{Kind: KindNode, Plural: "nodes", Aliases: []string{"node", "no"}, New: func() Object { return &Node{} }},
	{Kind: KindPod, Plural: "pods", Aliases: []string{"pod", "po"}, New: func() Object { return &Pod{} }},
	{Kind: KindReplicaSet, Plural: "replicasets", Aliases: []string{"replicaset", "rs"}, New: func() Object { return &ReplicaSet{} }},
	{Kind: KindDeployment, Plural: "deployments", Aliases: []string{"deployment", "deploy"}, New: func() Object { return &Deployment{} }},
	{Kind: KindService, Plural: "services", Aliases: []string{"service", "svc"}, New: func() Object { return &Service{} }},
	{Kind: KindJob, Plural: "jobs", Aliases: []string{"job"}, New: func() Object { return &Job{} }},
	{Kind: KindCronJob, Plural: "cronjobs", Aliases: []string{"cronjob", "cj"}, New: func() Object { return &CronJob{} }},
	{Kind: KindDaemonSet, Plural: "daemonsets", Aliases: []string{"daemonset", "ds"}, New: func() Object { return &DaemonSet{} }},
	{Kind: KindAutoscaler, Plural: "autoscalers", Aliases: []string{"autoscaler", "hpa"}, New: func() Object { return &Autoscaler{} }},
	{Kind: KindConfigMap, Plural: "configmaps", Aliases: []string{"configmap", "cm"}, New: func() Object { return &ConfigMap{} }},
	{Kind: KindSecret, Plural: "secrets", Aliases: []string{"secret"}, New: func() Object { return &Secret{} }},
	{Kind: KindIngress, Plural: "ingresses", Aliases: []string{"ingress", "ing", "routes"}, New: func() Object { return &Ingress{} }},
	{Kind: KindNotificationChannel, Plural: "notificationchannels", Aliases: []string{"notificationchannel", "notifiers", "notifier"}, New: func() Object { return &NotificationChannel{} }},
	{Kind: KindProject, Plural: "projects", Aliases: []string{"project", "proj"}, New: func() Object { return &Project{} }},
	{Kind: KindRole, Plural: "roles", Aliases: []string{"role"}, New: func() Object { return &Role{} }},
	{Kind: KindRoleBinding, Plural: "rolebindings", Aliases: []string{"rolebinding", "rb"}, New: func() Object { return &RoleBinding{} }},
}

// PersistedKinds lists the kinds stored in the state store.
func PersistedKinds() []string {
	kinds := make([]string, len(Resources))
	for i, r := range Resources {
		kinds[i] = r.Kind
	}
	return kinds
}

// LookupResource finds a resource by plural name, alias or kind (case-insensitive).
func LookupResource(name string) (ResourceInfo, bool) {
	n := strings.ToLower(name)
	for _, r := range Resources {
		if n == r.Plural || n == strings.ToLower(r.Kind) {
			return r, true
		}
		for _, a := range r.Aliases {
			if n == a {
				return r, true
			}
		}
	}
	return ResourceInfo{}, false
}

// ResetStatus clears the status of an object (used on create/update by users).
func ResetStatus(obj Object) {
	switch o := obj.(type) {
	case *Node:
		o.Status = NodeStatus{}
	case *Pod:
		o.Status = PodStatus{}
	case *ReplicaSet:
		o.Status = ReplicaSetStatus{}
	case *Deployment:
		o.Status = DeploymentStatus{}
	case *Service:
		o.Status = ServiceStatus{}
	case *Job:
		o.Status = JobStatus{}
	case *CronJob:
		o.Status = CronJobStatus{}
	case *DaemonSet:
		o.Status = DaemonSetStatus{}
	case *Autoscaler:
		o.Status = AutoscalerStatus{}
	case *NotificationChannel:
		o.Status = NotificationChannelStatus{}
	}
}

// CopyStatus copies the status of src into dst. Both must be the same kind.
func CopyStatus(dst, src Object) {
	switch d := dst.(type) {
	case *Node:
		d.Status = src.(*Node).Status
	case *Pod:
		d.Status = src.(*Pod).Status
	case *ReplicaSet:
		d.Status = src.(*ReplicaSet).Status
	case *Deployment:
		d.Status = src.(*Deployment).Status
	case *Service:
		d.Status = src.(*Service).Status
	case *Job:
		d.Status = src.(*Job).Status
	case *CronJob:
		d.Status = src.(*CronJob).Status
	case *DaemonSet:
		d.Status = src.(*DaemonSet).Status
	case *Autoscaler:
		d.Status = src.(*Autoscaler).Status
	case *NotificationChannel:
		d.Status = src.(*NotificationChannel).Status
	}
}

// SpecOf returns the spec of an object.
func SpecOf(obj Object) any {
	switch o := obj.(type) {
	case *Node:
		return o.Spec
	case *Pod:
		return o.Spec
	case *ReplicaSet:
		return o.Spec
	case *Deployment:
		return o.Spec
	case *Service:
		return o.Spec
	case *Job:
		return o.Spec
	case *CronJob:
		return o.Spec
	case *DaemonSet:
		return o.Spec
	case *Autoscaler:
		return o.Spec
	case *ConfigMap:
		return o.Data
	case *Secret:
		return o.Data
	case *Ingress:
		return o.Spec
	case *NotificationChannel:
		return o.Spec
	case *Project:
		return o.Spec
	case *Role:
		return o.Spec
	case *RoleBinding:
		return o.Spec
	}
	return nil
}

// SpecEqual reports whether two objects have semantically equal specs.
func SpecEqual(a, b Object) bool { return JSONEqual(SpecOf(a), SpecOf(b)) }

// JSONEqual compares two values by their JSON encoding.
func JSONEqual(a, b any) bool {
	ja, err1 := json.Marshal(a)
	jb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(ja) == string(jb)
}

// DeepCopy returns a deep copy of v using a JSON round trip.
func DeepCopy[T any](v *T) *T {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	out := new(T)
	if err := json.Unmarshal(b, out); err != nil {
		panic(err)
	}
	return out
}

// CopyMap returns a shallow copy of a string map (nil stays nil only if empty).
func CopyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func itoa(i int) string { return strconv.Itoa(i) }
