package api

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	nameRe     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
	portNameRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	labelKeyRe = regexp.MustCompile(`^([a-z0-9.-]+/)?[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$`)
	labelValRe = regexp.MustCompile(`^([A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?)?$`)
	envNameRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ValidationError collects all problems found in an object.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "invalid object: " + strings.Join(e.Problems, "; ")
}

type validator struct{ problems []string }

func (v *validator) addf(format string, args ...any) {
	v.problems = append(v.problems, fmt.Sprintf(format, args...))
}

func (v *validator) err() error {
	if len(v.problems) == 0 {
		return nil
	}
	return &ValidationError{Problems: v.problems}
}

// IsValidationError reports whether err is a *ValidationError.
func IsValidationError(err error) bool {
	var ve *ValidationError
	return errors.As(err, &ve)
}

// Validate checks an object (after defaults have been applied).
func Validate(obj Object) error {
	v := &validator{}
	meta := obj.GetObjectMeta()
	validateName(v, "metadata.name", meta.Name)
	validateLabels(v, "metadata.labels", meta.Labels)

	switch o := obj.(type) {
	case *Node:
		if o.Status.Capacity.CPU < 0 || o.Status.Capacity.Memory < 0 {
			v.addf("status.capacity: must not be negative")
		}
		if o.Status.Machine.CPU < 0 || o.Status.Machine.Memory < 0 {
			v.addf("status.machine: must not be negative")
		}
	case *Pod:
		validatePodSpec(v, "spec", &o.Spec)
	case *ReplicaSet:
		if o.Spec.Replicas < 0 {
			v.addf("spec.replicas: must not be negative")
		}
		validateSelector(v, o.Spec.Selector, o.Spec.Template.Metadata.Labels)
		validatePodSpec(v, "spec.template.spec", &o.Spec.Template.Spec)
	case *Deployment:
		validateDeployment(v, o)
	case *Service:
		validateService(v, o)
	default:
		validateMoreKinds(v, obj)
	}
	return v.err()
}

// CheckName reports what is wrong with the name of an object. field says
// where the name comes from.
func CheckName(field, name string) error {
	v := &validator{}
	validateName(v, field, name)
	return v.err()
}

func validateName(v *validator, field, name string) {
	switch {
	case name == "":
		v.addf("%s: required", field)
	case len(name) > 253:
		v.addf("%s: must be at most 253 characters", field)
	case !nameRe.MatchString(name):
		v.addf("%s: %q must consist of lower case alphanumerics, '-' or '.', and start and end with an alphanumeric", field, name)
	}
}

func validateLabels(v *validator, field string, labels map[string]string) {
	for k, val := range labels {
		if len(k) > 253 || !labelKeyRe.MatchString(k) {
			v.addf("%s: invalid key %q", field, k)
		}
		if len(val) > 63 || !labelValRe.MatchString(val) {
			v.addf("%s: invalid value %q for key %q", field, val, k)
		}
	}
}

func validateSelector(v *validator, selector, templateLabels map[string]string) {
	if len(selector) == 0 {
		v.addf("spec.selector: required")
		return
	}
	if !MatchLabels(selector, templateLabels) {
		v.addf("spec.selector: %s does not match template labels %s", FormatLabels(selector), FormatLabels(templateLabels))
	}
}

func validatePodSpec(v *validator, field string, s *PodSpec) {
	if len(s.Command) == 0 || strings.TrimSpace(s.Command[0]) == "" {
		v.addf("%s.command: required", field)
	}
	switch s.RestartPolicy {
	case RestartAlways, RestartOnFailure, RestartNever:
	default:
		v.addf("%s.restartPolicy: must be Always, OnFailure or Never", field)
	}
	for i, e := range s.Env {
		if e.Name == "" || !envNameRe.MatchString(e.Name) {
			v.addf("%s.env[%d].name: invalid environment variable name %q", field, i, e.Name)
		}
	}
	names := map[string]bool{}
	for i, p := range s.Ports {
		f := fmt.Sprintf("%s.ports[%d]", field, i)
		if p.Name == "" || len(p.Name) > 15 || !portNameRe.MatchString(p.Name) {
			v.addf("%s.name: %q must be a lower case alphanumeric name of at most 15 characters", f, p.Name)
		}
		if names[p.Name] {
			v.addf("%s.name: duplicate port name %q", f, p.Name)
		}
		names[p.Name] = true
		if p.HostPort < 0 || p.HostPort > 65535 {
			v.addf("%s.hostPort: must be between 0 and 65535", f)
		}
	}
	if s.Resources.Requests.CPU < 0 || s.Resources.Requests.Memory < 0 {
		v.addf("%s.resources.requests: must not be negative", field)
	}
	validatePodExtras(v, field, s)
	validateProbe(v, field+".livenessProbe", s.LivenessProbe, names)
	validateProbe(v, field+".readinessProbe", s.ReadinessProbe, names)
	if s.TerminationGracePeriodSeconds < 0 {
		v.addf("%s.terminationGracePeriodSeconds: must not be negative", field)
	}
}

func validateProbe(v *validator, field string, p *Probe, ports map[string]bool) {
	if p == nil {
		return
	}
	handlers := 0
	checkPort := func(port string) {
		if port == "" {
			v.addf("%s: port is required", field)
			return
		}
		if n, err := strconv.Atoi(port); err == nil {
			if n < 1 || n > 65535 {
				v.addf("%s: port %d out of range", field, n)
			}
			return
		}
		if !ports[port] {
			v.addf("%s: port %q is not declared in spec.ports", field, port)
		}
	}
	if p.HTTPGet != nil {
		handlers++
		checkPort(p.HTTPGet.Port)
	}
	if p.TCPSocket != nil {
		handlers++
		checkPort(p.TCPSocket.Port)
	}
	if p.Exec != nil {
		handlers++
		if len(p.Exec.Command) == 0 {
			v.addf("%s.exec.command: required", field)
		}
	}
	if handlers != 1 {
		v.addf("%s: exactly one of httpGet, tcpSocket or exec must be set", field)
	}
	if p.InitialDelaySeconds < 0 || p.PeriodSeconds < 1 || p.TimeoutSeconds < 1 || p.FailureThreshold < 1 || p.SuccessThreshold < 1 {
		v.addf("%s: timing values must be positive", field)
	}
}

func validateDeployment(v *validator, d *Deployment) {
	if d.Spec.Replicas != nil && *d.Spec.Replicas < 0 {
		v.addf("spec.replicas: must not be negative")
	}
	validateLabels(v, "spec.template.metadata.labels", d.Spec.Template.Metadata.Labels)
	validateSelector(v, d.Spec.Selector, d.Spec.Template.Metadata.Labels)
	if _, ok := d.Spec.Template.Metadata.Labels[LabelPodTemplateHash]; ok {
		v.addf("spec.template.metadata.labels: %q is reserved", LabelPodTemplateHash)
	}
	switch d.Spec.Strategy.Type {
	case RollingUpdateStrategy:
		if ru := d.Spec.Strategy.RollingUpdate; ru != nil {
			if _, err := ru.MaxSurge.Resolve(1, true); err != nil {
				v.addf("spec.strategy.rollingUpdate.maxSurge: %v", err)
			}
			if _, err := ru.MaxUnavailable.Resolve(1, false); err != nil {
				v.addf("spec.strategy.rollingUpdate.maxUnavailable: %v", err)
			}
		}
	case RecreateStrategy:
	default:
		v.addf("spec.strategy.type: must be RollingUpdate or Recreate")
	}
	if d.Spec.RevisionHistoryLimit != nil && *d.Spec.RevisionHistoryLimit < 0 {
		v.addf("spec.revisionHistoryLimit: must not be negative")
	}
	validatePodSpec(v, "spec.template.spec", &d.Spec.Template.Spec)
}

func validateService(v *validator, s *Service) {
	if len(s.Spec.Selector) == 0 {
		v.addf("spec.selector: required")
	}
	validateLabels(v, "spec.selector", s.Spec.Selector)
	if len(s.Spec.Ports) == 0 {
		v.addf("spec.ports: at least one port is required")
	}
	seenPort := map[int]bool{}
	seenKey := map[string]bool{}
	for i, p := range s.Spec.Ports {
		f := fmt.Sprintf("spec.ports[%d]", i)
		if p.Port < 1 || p.Port > 65535 {
			v.addf("%s.port: must be between 1 and 65535", f)
		}
		if seenPort[p.Port] {
			v.addf("%s.port: duplicate port %d", f, p.Port)
		}
		seenPort[p.Port] = true
		if seenKey[p.Key()] {
			v.addf("%s.name: duplicate port name %q", f, p.Key())
		}
		seenKey[p.Key()] = true
		if len(s.Spec.Ports) > 1 && p.Name == "" {
			v.addf("%s.name: required when a service has more than one port", f)
		}
	}
}
