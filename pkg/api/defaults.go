package api

// Default values.
const (
	DefaultGracePeriodSeconds   = 10
	DefaultRevisionHistoryLimit = 10
	DefaultMaxSurge             = IntOrPercent("25%")
	DefaultMaxUnavailable       = IntOrPercent("25%")
)

// SetDefaults fills in optional fields of an object.
func SetDefaults(obj Object) {
	tm := obj.GetTypeMeta()
	tm.Kind = obj.GetKind()
	tm.APIVersion = APIVersion

	switch o := obj.(type) {
	case *Pod:
		defaultPodSpec(&o.Spec)
	case *ReplicaSet:
		defaultPodSpec(&o.Spec.Template.Spec)
	case *Deployment:
		defaultDeployment(o)
	case *Job, *CronJob, *DaemonSet, *Autoscaler, *Ingress, *NotificationChannel:
		defaultMoreKinds(obj)
	case *Service:
		for i := range o.Spec.Ports {
			p := &o.Spec.Ports[i]
			if p.TargetPort == "" && p.Name != "" {
				p.TargetPort = p.Name
			}
		}
	}
}

func defaultPodSpec(s *PodSpec) {
	if s.RestartPolicy == "" {
		s.RestartPolicy = RestartAlways
	}
	if s.TerminationGracePeriodSeconds == 0 {
		s.TerminationGracePeriodSeconds = DefaultGracePeriodSeconds
	}
	defaultProbe(s.LivenessProbe)
	defaultProbe(s.ReadinessProbe)
}

func defaultProbe(p *Probe) {
	if p == nil {
		return
	}
	if p.PeriodSeconds == 0 {
		p.PeriodSeconds = 5
	}
	if p.TimeoutSeconds == 0 {
		p.TimeoutSeconds = 1
	}
	if p.FailureThreshold == 0 {
		p.FailureThreshold = 3
	}
	if p.SuccessThreshold == 0 {
		p.SuccessThreshold = 1
	}
	if p.HTTPGet != nil && p.HTTPGet.Path == "" {
		p.HTTPGet.Path = "/"
	}
}

func defaultDeployment(d *Deployment) {
	if d.Spec.Replicas == nil {
		one := 1
		d.Spec.Replicas = &one
	}
	if len(d.Spec.Template.Metadata.Labels) == 0 {
		d.Spec.Template.Metadata.Labels = map[string]string{"app": d.Metadata.Name}
	}
	if len(d.Spec.Selector) == 0 {
		d.Spec.Selector = CopyMap(d.Spec.Template.Metadata.Labels)
	}
	if d.Spec.Strategy.Type == "" {
		d.Spec.Strategy.Type = RollingUpdateStrategy
	}
	if d.Spec.Strategy.Type == RollingUpdateStrategy {
		if d.Spec.Strategy.RollingUpdate == nil {
			d.Spec.Strategy.RollingUpdate = &RollingUpdate{}
		}
		ru := d.Spec.Strategy.RollingUpdate
		if ru.MaxSurge == "" {
			ru.MaxSurge = DefaultMaxSurge
		}
		if ru.MaxUnavailable == "" {
			ru.MaxUnavailable = DefaultMaxUnavailable
		}
	} else {
		d.Spec.Strategy.RollingUpdate = nil
	}
	if d.Spec.RevisionHistoryLimit == nil {
		n := DefaultRevisionHistoryLimit
		d.Spec.RevisionHistoryLimit = &n
	}
	defaultPodSpec(&d.Spec.Template.Spec)
}

// RollingParams resolves maxSurge and maxUnavailable to absolute numbers.
// Like Kubernetes, surge rounds up, unavailability rounds down, and if both
// resolve to zero maxUnavailable becomes 1 so a rollout can make progress.
func RollingParams(d *Deployment) (maxSurge, maxUnavailable int) {
	ru := d.Spec.Strategy.RollingUpdate
	if ru == nil {
		ru = &RollingUpdate{MaxSurge: DefaultMaxSurge, MaxUnavailable: DefaultMaxUnavailable}
	}
	want := d.DesiredReplicas()
	maxSurge, _ = ru.MaxSurge.Resolve(want, true)
	maxUnavailable, _ = ru.MaxUnavailable.Resolve(want, false)
	if maxSurge == 0 && maxUnavailable == 0 {
		maxUnavailable = 1
	}
	return maxSurge, maxUnavailable
}
