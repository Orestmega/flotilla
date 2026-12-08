package api

import (
	"fmt"
	"net/url"
	"strings"
)

func intPtr(n int) *int { return &n }

func defaultJobSpec(s *JobSpec) {
	if s.Completions == nil {
		s.Completions = intPtr(1)
	}
	if s.Parallelism == nil {
		s.Parallelism = intPtr(1)
	}
	if s.BackoffLimit == nil {
		s.BackoffLimit = intPtr(3)
	}
	if s.Template.Spec.RestartPolicy == "" {
		s.Template.Spec.RestartPolicy = RestartNever
	}
	defaultPodSpec(&s.Template.Spec)
}

func defaultMoreKinds(obj Object) {
	switch o := obj.(type) {
	case *Job:
		defaultJobSpec(&o.Spec)
	case *CronJob:
		if o.Spec.ConcurrencyPolicy == "" {
			o.Spec.ConcurrencyPolicy = ConcurrencyAllow
		}
		if o.Spec.SuccessfulJobsHistoryLimit == nil {
			o.Spec.SuccessfulJobsHistoryLimit = intPtr(3)
		}
		if o.Spec.FailedJobsHistoryLimit == nil {
			o.Spec.FailedJobsHistoryLimit = intPtr(1)
		}
		defaultJobSpec(&o.Spec.JobTemplate.Spec)
	case *DaemonSet:
		if len(o.Spec.Template.Metadata.Labels) == 0 {
			o.Spec.Template.Metadata.Labels = map[string]string{"app": o.Metadata.Name}
		}
		if len(o.Spec.Selector) == 0 {
			o.Spec.Selector = CopyMap(o.Spec.Template.Metadata.Labels)
		}
		defaultPodSpec(&o.Spec.Template.Spec)
	case *Autoscaler:
		if o.Spec.MinReplicas == 0 {
			o.Spec.MinReplicas = 1
		}
		if o.Spec.TargetCPUPercent == 0 && o.Spec.TargetMemoryPercent == 0 {
			o.Spec.TargetCPUPercent = 70
		}
	case *Ingress:
		for i := range o.Spec.Rules {
			for j := range o.Spec.Rules[i].Paths {
				p := &o.Spec.Rules[i].Paths[j]
				if p.Path == "" {
					p.Path = "/"
				}
				if !strings.HasPrefix(p.Path, "/") {
					p.Path = "/" + p.Path
				}
			}
		}
	case *NotificationChannel:
		if len(o.Spec.Events) == 0 {
			o.Spec.Events = append([]string(nil), AllNotifyEvents...)
		}
	}
}

func validateMoreKinds(v *validator, obj Object) {
	validateRBAC(v, obj)
	switch o := obj.(type) {
	case *Job:
		validateJobSpec(v, "spec", &o.Spec)
	case *CronJob:
		if _, err := ParseSchedule(o.Spec.Schedule); err != nil {
			v.addf("spec.schedule: %v", err)
		}
		switch o.Spec.ConcurrencyPolicy {
		case ConcurrencyAllow, ConcurrencyForbid, ConcurrencyReplace:
		default:
			v.addf("spec.concurrencyPolicy: must be Allow, Forbid or Replace")
		}
		validateJobSpec(v, "spec.jobTemplate.spec", &o.Spec.JobTemplate.Spec)
	case *DaemonSet:
		validateSelector(v, o.Spec.Selector, o.Spec.Template.Metadata.Labels)
		validatePodSpec(v, "spec.template.spec", &o.Spec.Template.Spec)
	case *Autoscaler:
		if o.Spec.Target == "" {
			v.addf("spec.target: required (name of the deployment to scale)")
		}
		if o.Spec.MinReplicas < 1 {
			v.addf("spec.minReplicas: must be at least 1")
		}
		if o.Spec.MaxReplicas < o.Spec.MinReplicas {
			v.addf("spec.maxReplicas: must be >= minReplicas")
		}
		if o.Spec.MaxReplicas > 100 {
			v.addf("spec.maxReplicas: must be at most 100")
		}
		if o.Spec.TargetCPUPercent < 0 || o.Spec.TargetCPUPercent > 1000 || o.Spec.TargetMemoryPercent < 0 || o.Spec.TargetMemoryPercent > 1000 {
			v.addf("spec: target percentages must be between 1 and 1000")
		}
	case *ConfigMap:
		validateDataKeys(v, o.Data)
	case *Secret:
		validateDataKeys(v, o.Data)
	case *Ingress:
		if len(o.Spec.Rules) == 0 {
			v.addf("spec.rules: at least one rule is required")
		}
		for i, r := range o.Spec.Rules {
			if strings.ContainsAny(r.Host, " /:") {
				v.addf("spec.rules[%d].host: %q is not a host name", i, r.Host)
			}
			if len(r.Paths) == 0 {
				v.addf("spec.rules[%d].paths: at least one path is required", i)
			}
			for j, p := range r.Paths {
				if p.Service == "" {
					v.addf("spec.rules[%d].paths[%d].service: required", i, j)
				}
			}
		}
	case *NotificationChannel:
		s := o.Spec
		switch s.Type {
		case ChannelTelegram:
			if s.TelegramToken == "" || s.TelegramChatID == "" {
				v.addf("spec: telegramToken and telegramChatID are required for Telegram")
			}
		case ChannelDiscord, ChannelSlack, ChannelWebhook:
			if u, err := url.Parse(s.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				v.addf("spec.url: a valid http(s) URL is required")
			}
		default:
			v.addf("spec.type: must be telegram, discord, slack or webhook")
		}
		for _, e := range s.Events {
			if !contains(AllNotifyEvents, e) {
				v.addf("spec.events: unknown event %q (allowed: %s)", e, strings.Join(AllNotifyEvents, ", "))
			}
		}
	case *Project:
		if len(o.Metadata.Name) > 40 {
			v.addf("metadata.name: project names must be at most 40 characters")
		}
	}
}

func validateJobSpec(v *validator, field string, s *JobSpec) {
	if s.Completions != nil && *s.Completions < 1 {
		v.addf("%s.completions: must be at least 1", field)
	}
	if s.Parallelism != nil && *s.Parallelism < 1 {
		v.addf("%s.parallelism: must be at least 1", field)
	}
	if s.BackoffLimit != nil && *s.BackoffLimit < 0 {
		v.addf("%s.backoffLimit: must not be negative", field)
	}
	if s.Template.Spec.RestartPolicy == RestartAlways {
		v.addf("%s.template.spec.restartPolicy: jobs must use OnFailure or Never", field)
	}
	validatePodSpec(v, field+".template.spec", &s.Template.Spec)
}

func validateDataKeys(v *validator, data map[string]string) {
	for k := range data {
		if k == "" || strings.ContainsAny(k, `/\`) || k == "." || k == ".." {
			v.addf("data: invalid key %q", k)
		}
	}
}

// validatePodExtras checks the newer pod spec fields.
func validatePodExtras(v *validator, field string, s *PodSpec) {
	for i, e := range s.Env {
		if e.ValueFrom != nil {
			refs := 0
			for _, r := range []*KeyRef{e.ValueFrom.ConfigMapKeyRef, e.ValueFrom.SecretKeyRef} {
				if r != nil {
					refs++
					if r.Name == "" || r.Key == "" {
						v.addf("%s.env[%d].valueFrom: name and key are required", field, i)
					}
				}
			}
			if refs != 1 || e.Value != "" {
				v.addf("%s.env[%d]: set either value or exactly one valueFrom source", field, i)
			}
		}
	}
	for i, ef := range s.EnvFrom {
		if (ef.ConfigMapRef == nil) == (ef.SecretRef == nil) {
			v.addf("%s.envFrom[%d]: set exactly one of configMapRef or secretRef", field, i)
		}
	}
	names := map[string]bool{}
	for i, vol := range s.Volumes {
		f := fmt.Sprintf("%s.volumes[%d]", field, i)
		if !portNameRe.MatchString(vol.Name) {
			v.addf("%s.name: %q must be a lower case alphanumeric name", f, vol.Name)
		}
		if names[vol.Name] {
			v.addf("%s.name: duplicate volume %q", f, vol.Name)
		}
		names[vol.Name] = true
		sources := 0
		if vol.EmptyDir != nil {
			sources++
		}
		if vol.Persistent != nil {
			sources++
		}
		for _, s := range []string{vol.HostPath, vol.ConfigMap, vol.Secret} {
			if s != "" {
				sources++
			}
		}
		if sources != 1 {
			v.addf("%s: exactly one of emptyDir, persistent, hostPath, configMap or secret must be set", f)
		}
	}
	if g := s.Source; g != nil {
		if g.Git == nil {
			v.addf("%s.source: git is required", field)
		} else if u := g.Git.URL; u == "" || strings.ContainsAny(u, " \n") || strings.HasPrefix(u, "-") {
			v.addf("%s.source.git.url: a repository URL is required", field)
		} else if strings.Contains(g.Git.Subdir, "..") {
			v.addf("%s.source.git.subdir: must stay inside the repository", field)
		}
	}
	req, lim := s.Resources.Requests, s.Resources.Limits
	if lim.Memory < 0 || lim.CPU < 0 {
		v.addf("%s.resources.limits: must not be negative", field)
	}
	if lim.Memory > 0 && req.Memory > lim.Memory {
		v.addf("%s.resources: memory request must not exceed the limit", field)
	}
	if lim.CPU > 0 && req.CPU > lim.CPU {
		v.addf("%s.resources: CPU request must not exceed the limit", field)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
