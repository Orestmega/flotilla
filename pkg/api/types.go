// Package api defines the resource model of flotilla: nodes, pods,
// replica sets, deployments, services and events.
//
// The model deliberately mirrors the Kubernetes object model
// (TypeMeta + ObjectMeta + Spec + Status), so manifests look familiar.
package api

import (
	"encoding/json"
	"time"
)

// APIVersion is the only API version served by flotilla.
const APIVersion = "flotilla/v1"

// Resource kinds.
const (
	KindNode       = "Node"
	KindPod        = "Pod"
	KindReplicaSet = "ReplicaSet"
	KindDeployment = "Deployment"
	KindService    = "Service"
	KindEvent      = "Event"
)

// Well-known labels and annotations.
const (
	LabelPodTemplateHash  = "pod-template-hash"
	AnnotationRevision    = "flotilla.io/revision"
	AnnotationChangeCause = "flotilla.io/change-cause"
	AnnotationRestartedAt = "flotilla.io/restartedAt"
)

// Object is implemented by every persisted resource.
type Object interface {
	GetKind() string
	GetTypeMeta() *TypeMeta
	GetObjectMeta() *ObjectMeta
}

// TypeMeta describes the type of an object.
type TypeMeta struct {
	APIVersion string `json:"apiVersion,omitempty"`
	Kind       string `json:"kind,omitempty"`
}

// GetTypeMeta returns the type metadata.
func (t *TypeMeta) GetTypeMeta() *TypeMeta { return t }

// ObjectMeta is the metadata shared by all objects.
type ObjectMeta struct {
	Name              string            `json:"name"`
	UID               string            `json:"uid,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Annotations       map[string]string `json:"annotations,omitempty"`
	ResourceVersion   uint64            `json:"resourceVersion,omitempty"`
	Generation        int64             `json:"generation,omitempty"`
	CreationTimestamp time.Time         `json:"creationTimestamp"`
	DeletionTimestamp *time.Time        `json:"deletionTimestamp,omitempty"`
	OwnerReferences   []OwnerReference  `json:"ownerReferences,omitempty"`
}

// OwnerReference points to the object that manages this one.
type OwnerReference struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	UID  string `json:"uid"`
}

// Owner returns the owner reference of the given kind, if any.
func (m *ObjectMeta) Owner(kind string) *OwnerReference {
	for i := range m.OwnerReferences {
		if m.OwnerReferences[i].Kind == kind {
			return &m.OwnerReferences[i]
		}
	}
	return nil
}

// ---------------------------------------------------------------- Node

// NodeState is the health of a node as seen by the control plane.
type NodeState string

const (
	NodeReady    NodeState = "Ready"
	NodeNotReady NodeState = "NotReady"
)

// Node is a worker machine running flotilla-agent.
type Node struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta `json:"metadata"`
	Spec     NodeSpec   `json:"spec"`
	Status   NodeStatus `json:"status"`
}

// NodeSpec holds the user-controlled part of a node.
type NodeSpec struct {
	// Unschedulable (cordon) prevents new pods from being placed on the node.
	Unschedulable bool `json:"unschedulable,omitempty"`
}

// NodeStatus is reported by the agent via heartbeats.
type NodeStatus struct {
	State   NodeState `json:"state,omitempty"`
	Message string    `json:"message,omitempty"`
	Address string    `json:"address,omitempty"` // agent API (host:port)
	// APICertSHA256 pins the agent API's certificate when it serves HTTPS
	// (reported over the already authenticated, encrypted connection).
	APICertSHA256 string       `json:"apiCertSHA256,omitempty"`
	HostIP        string       `json:"hostIP,omitempty"` // address workloads are reachable on
	Capacity      ResourceList `json:"capacity"`         // offered to apps
	// Machine is everything the computer has. Capacity can be limited to a
	// part of it, but usage is measured for the whole computer, so that is
	// what it must be compared with. Missing when an older agent reports.
	Machine       ResourceList `json:"machine,omitzero"`
	LastHeartbeat time.Time    `json:"lastHeartbeat"`
	AgentVersion  string       `json:"agentVersion,omitempty"`
	OS            string       `json:"os,omitempty"`
	Arch          string       `json:"arch,omitempty"`
}

func (*Node) GetKind() string                            { return KindNode }
func (n *Node) GetObjectMeta() *ObjectMeta               { return &n.Metadata }
func (n *Node) IsReady() bool                            { return n.Status.State == NodeReady }
func (n *Node) IsSchedulable() bool                      { return n.IsReady() && !n.Spec.Unschedulable }
func (n *Node) HeartbeatAge(now time.Time) time.Duration { return now.Sub(n.Status.LastHeartbeat) }

// ---------------------------------------------------------------- Pod

// PodPhase is the high-level lifecycle phase of a pod.
type PodPhase string

const (
	PodPending   PodPhase = "Pending"
	PodRunning   PodPhase = "Running"
	PodSucceeded PodPhase = "Succeeded"
	PodFailed    PodPhase = "Failed"
)

// RestartPolicy controls what the agent does when a pod's process exits.
type RestartPolicy string

const (
	RestartAlways    RestartPolicy = "Always"
	RestartOnFailure RestartPolicy = "OnFailure"
	RestartNever     RestartPolicy = "Never"
)

// Pod is the smallest schedulable unit: one supervised OS process.
type Pod struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta `json:"metadata"`
	Spec     PodSpec    `json:"spec"`
	Status   PodStatus  `json:"status"`
}

// PodSpec describes the process to run.
type PodSpec struct {
	// NodeName is set by the scheduler when the pod is bound to a node.
	NodeName     string            `json:"nodeName,omitempty"`
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`

	// Command is the executable and its leading arguments. $(VAR) references
	// to environment variables (including PORT) are expanded.
	Command    []string        `json:"command"`
	Args       []string        `json:"args,omitempty"`
	Env        []EnvVar        `json:"env,omitempty"`
	EnvFrom    []EnvFromSource `json:"envFrom,omitempty"`
	WorkingDir string          `json:"workingDir,omitempty"`

	// Source fetches the program (e.g. from Git) before it is started.
	Source *SourceSpec `json:"source,omitempty"`
	// Volumes give the process directories that outlive restarts.
	Volumes []Volume `json:"volumes,omitempty"`

	// Ports are allocated by the agent on the node and exposed to the
	// process as PORT (first port) and FLOTILLA_PORT_<NAME>.
	Ports []PortSpec `json:"ports,omitempty"`

	Resources      ResourceRequirements `json:"resources,omitempty"`
	LivenessProbe  *Probe               `json:"livenessProbe,omitempty"`
	ReadinessProbe *Probe               `json:"readinessProbe,omitempty"`
	RestartPolicy  RestartPolicy        `json:"restartPolicy,omitempty"`

	TerminationGracePeriodSeconds int `json:"terminationGracePeriodSeconds,omitempty"`
}

// EnvVar is an environment variable passed to the process. The value is
// either literal or taken from a ConfigMap / Secret.
type EnvVar struct {
	Name      string        `json:"name"`
	Value     string        `json:"value"`
	ValueFrom *EnvVarSource `json:"valueFrom,omitempty"`
}

// PortSpec declares a named port the process listens on.
type PortSpec struct {
	Name string `json:"name"`
	// HostPort pins the port. Zero means "allocate dynamically".
	HostPort int `json:"hostPort,omitempty"`
}

// ResourceRequirements describes the resources a pod needs. Requests are
// used for scheduling; a memory limit restarts a process that uses more.
type ResourceRequirements struct {
	Requests ResourceList `json:"requests,omitempty"`
	Limits   ResourceList `json:"limits,omitempty"`
}

// MarshalJSON omits empty limits. Template hashes are computed from the
// JSON encoding, so adding fields must not change the encoding of existing
// templates (that would restart every app after an upgrade).
func (r ResourceRequirements) MarshalJSON() ([]byte, error) {
	type out struct {
		Requests ResourceList  `json:"requests"`
		Limits   *ResourceList `json:"limits,omitempty"`
	}
	o := out{Requests: r.Requests}
	if r.Limits != (ResourceList{}) {
		o.Limits = &r.Limits
	}
	return json.Marshal(o)
}

// ResourceList is a set of resource amounts.
type ResourceList struct {
	CPU    CPU    `json:"cpu,omitempty"`
	Memory Memory `json:"memory,omitempty"`
}

// Add returns r + o.
func (r ResourceList) Add(o ResourceList) ResourceList {
	return ResourceList{CPU: r.CPU + o.CPU, Memory: r.Memory + o.Memory}
}

// Probe is a periodic health check. Exactly one handler must be set.
type Probe struct {
	HTTPGet   *HTTPGetAction   `json:"httpGet,omitempty"`
	TCPSocket *TCPSocketAction `json:"tcpSocket,omitempty"`
	Exec      *ExecAction      `json:"exec,omitempty"`

	InitialDelaySeconds int `json:"initialDelaySeconds,omitempty"`
	PeriodSeconds       int `json:"periodSeconds,omitempty"`
	TimeoutSeconds      int `json:"timeoutSeconds,omitempty"`
	FailureThreshold    int `json:"failureThreshold,omitempty"`
	SuccessThreshold    int `json:"successThreshold,omitempty"`
}

// HTTPGetAction probes an HTTP endpoint; 2xx and 3xx mean healthy.
type HTTPGetAction struct {
	Path string `json:"path,omitempty"`
	Port string `json:"port"` // port name or number
}

// TCPSocketAction probes by opening a TCP connection.
type TCPSocketAction struct {
	Port string `json:"port"`
}

// ExecAction runs a command; exit code 0 means healthy.
type ExecAction struct {
	Command []string `json:"command"`
}

// PodStatus is reported by the agent running the pod.
type PodStatus struct {
	Phase        PodPhase       `json:"phase,omitempty"`
	Ready        bool           `json:"ready"`
	HostIP       string         `json:"hostIP,omitempty"`
	Ports        map[string]int `json:"ports,omitempty"` // port name -> host port
	PID          int            `json:"pid,omitempty"`
	RestartCount int            `json:"restartCount,omitempty"`
	StartedAt    *time.Time     `json:"startedAt,omitempty"`
	LastExitCode *int           `json:"lastExitCode,omitempty"`
	// Reason is a short CamelCase explanation, e.g. Unschedulable or CrashLoopBackOff.
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

func (*Pod) GetKind() string              { return KindPod }
func (p *Pod) GetObjectMeta() *ObjectMeta { return &p.Metadata }

// IsTerminal reports whether the pod has finished and will not run again.
func (p *Pod) IsTerminal() bool {
	return p.Status.Phase == PodSucceeded || p.Status.Phase == PodFailed
}

// IsTerminating reports whether deletion of the pod has been requested.
func (p *Pod) IsTerminating() bool { return p.Metadata.DeletionTimestamp != nil }

// IsActive reports whether the pod counts towards a replica set's replicas.
func (p *Pod) IsActive() bool { return !p.IsTerminal() && !p.IsTerminating() }

// IsReady reports whether the pod should receive traffic.
func (p *Pod) IsReady() bool {
	return p.Status.Phase == PodRunning && p.Status.Ready && !p.IsTerminating()
}

// DisplayStatus is the short status shown by the CLI and UI.
func (p *Pod) DisplayStatus() string {
	switch {
	case p.IsTerminating():
		return "Terminating"
	case p.Status.Reason != "" && !p.IsTerminal():
		return p.Status.Reason
	case p.Status.Phase == "":
		return string(PodPending)
	default:
		return string(p.Status.Phase)
	}
}

// ---------------------------------------------------------------- Templates & workloads

// PodTemplate is the blueprint used by controllers to create pods.
type PodTemplate struct {
	Metadata TemplateMeta `json:"metadata"`
	Spec     PodSpec      `json:"spec"`
}

// TemplateMeta is the subset of metadata allowed in a pod template.
type TemplateMeta struct {
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// ReplicaSet keeps a fixed number of identical pods running.
type ReplicaSet struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta       `json:"metadata"`
	Spec     ReplicaSetSpec   `json:"spec"`
	Status   ReplicaSetStatus `json:"status"`
}

// ReplicaSetSpec is the desired state of a replica set.
type ReplicaSetSpec struct {
	Replicas int               `json:"replicas"`
	Selector map[string]string `json:"selector"`
	Template PodTemplate       `json:"template"`
}

// ReplicaSetStatus is the observed state of a replica set.
type ReplicaSetStatus struct {
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	Replicas           int   `json:"replicas"`
	ReadyReplicas      int   `json:"readyReplicas"`
}

func (*ReplicaSet) GetKind() string              { return KindReplicaSet }
func (r *ReplicaSet) GetObjectMeta() *ObjectMeta { return &r.Metadata }

// DeploymentStrategyType selects how pods are replaced on updates.
type DeploymentStrategyType string

const (
	RollingUpdateStrategy DeploymentStrategyType = "RollingUpdate"
	RecreateStrategy      DeploymentStrategyType = "Recreate"
)

// Deployment manages replica sets to roll out new versions of a pod template.
type Deployment struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta       `json:"metadata"`
	Spec     DeploymentSpec   `json:"spec"`
	Status   DeploymentStatus `json:"status"`
}

// DeploymentSpec is the desired state of a deployment.
type DeploymentSpec struct {
	Replicas             *int               `json:"replicas,omitempty"`
	Selector             map[string]string  `json:"selector,omitempty"`
	Template             PodTemplate        `json:"template"`
	Strategy             DeploymentStrategy `json:"strategy,omitempty"`
	RevisionHistoryLimit *int               `json:"revisionHistoryLimit,omitempty"`
}

// DeploymentStrategy configures rollouts.
type DeploymentStrategy struct {
	Type          DeploymentStrategyType `json:"type,omitempty"`
	RollingUpdate *RollingUpdate         `json:"rollingUpdate,omitempty"`
}

// RollingUpdate bounds how many pods may be added or missing during a rollout.
type RollingUpdate struct {
	MaxSurge       IntOrPercent `json:"maxSurge,omitempty"`
	MaxUnavailable IntOrPercent `json:"maxUnavailable,omitempty"`
}

// DeploymentStatus is the observed state of a deployment.
type DeploymentStatus struct {
	ObservedGeneration  int64  `json:"observedGeneration,omitempty"`
	Revision            int64  `json:"revision,omitempty"`
	AvailableRevision   int64  `json:"availableRevision,omitempty"` // the newest one that has been rolled out completely
	Replicas            int    `json:"replicas"`
	UpdatedReplicas     int    `json:"updatedReplicas"`
	ReadyReplicas       int    `json:"readyReplicas"`
	UnavailableReplicas int    `json:"unavailableReplicas"`
	Phase               string `json:"phase,omitempty"` // Progressing | Complete
	// GitError says why the newest commit could not be found. A check that
	// goes well removes it.
	GitError *GitError `json:"gitError,omitempty"`
}

// GitError is a failed look for the newest commit of a branch.
type GitError struct {
	Message    string `json:"message"`
	Generation int64  `json:"generation"` // of the deployment that was looked at
}

func (*Deployment) GetKind() string              { return KindDeployment }
func (d *Deployment) GetObjectMeta() *ObjectMeta { return &d.Metadata }

// DesiredReplicas returns spec.replicas with the default applied.
func (d *Deployment) DesiredReplicas() int {
	if d.Spec.Replicas == nil {
		return 1
	}
	return *d.Spec.Replicas
}

// RolloutComplete reports whether the latest spec is fully rolled out.
func (d *Deployment) RolloutComplete() bool {
	want := d.DesiredReplicas()
	s := d.Status
	return s.ObservedGeneration >= d.Metadata.Generation &&
		s.UpdatedReplicas == want && s.Replicas == want && s.ReadyReplicas == want
}

// ---------------------------------------------------------------- Service

// Service exposes a set of pods behind a single, stable TCP port that is
// load-balanced by the flotilla proxy.
type Service struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta    `json:"metadata"`
	Spec     ServiceSpec   `json:"spec"`
	Status   ServiceStatus `json:"status"`
}

// ServiceSpec is the desired state of a service.
type ServiceSpec struct {
	Selector map[string]string `json:"selector"`
	Ports    []ServicePort     `json:"ports"`
}

// ServicePort maps a proxy port to a named pod port.
type ServicePort struct {
	Name string `json:"name,omitempty"`
	// Port is the TCP port the proxy listens on.
	Port int `json:"port"`
	// TargetPort is the pod port name (or number). Defaults to the pod's first port.
	TargetPort string `json:"targetPort,omitempty"`
}

// Key identifies the port inside Endpoint.Addresses.
func (p ServicePort) Key() string {
	if p.Name != "" {
		return p.Name
	}
	return itoa(p.Port)
}

// ServiceStatus lists the ready backends of a service.
type ServiceStatus struct {
	Endpoints []Endpoint `json:"endpoints,omitempty"`
}

// Endpoint is one ready pod backing a service.
type Endpoint struct {
	Pod  string `json:"pod"`
	Node string `json:"node"`
	// Addresses maps ServicePort.Key() to host:port.
	Addresses map[string]string `json:"addresses"`
}

func (*Service) GetKind() string              { return KindService }
func (s *Service) GetObjectMeta() *ObjectMeta { return &s.Metadata }

// ---------------------------------------------------------------- Event

// Event records something that happened to an object. Events are not kept
// in the state store: the control plane has a separate, bounded log of the
// newest ones (package events).
type Event struct {
	TypeMeta       `json:",inline"`
	Metadata       ObjectMeta      `json:"metadata"`
	InvolvedObject ObjectReference `json:"involvedObject"`
	Type           string          `json:"type"` // Normal | Warning
	Reason         string          `json:"reason"`
	Message        string          `json:"message"`
	Source         string          `json:"source,omitempty"`
	Count          int             `json:"count"`
	FirstTimestamp time.Time       `json:"firstTimestamp"`
	LastTimestamp  time.Time       `json:"lastTimestamp"`
}

// ObjectReference identifies an object.
type ObjectReference struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Event types.
const (
	EventNormal  = "Normal"
	EventWarning = "Warning"
)

func (*Event) GetKind() string              { return KindEvent }
func (e *Event) GetObjectMeta() *ObjectMeta { return &e.Metadata }

// ---------------------------------------------------------------- Watch & lists

// Watch event types.
const (
	Added    = "ADDED"
	Modified = "MODIFIED"
	Deleted  = "DELETED"
)

// WatchEvent is a change notification streamed by the API server.
type WatchEvent struct {
	Type            string          `json:"type"`
	Kind            string          `json:"kind"`
	Name            string          `json:"name"`
	ResourceVersion uint64          `json:"resourceVersion"`
	Object          json.RawMessage `json:"object,omitempty"`
}

// List is the envelope returned by list endpoints.
type List[T any] struct {
	Kind  string `json:"kind"`
	Items []T    `json:"items"`
}

// Status is the error envelope returned by the API server.
type Status struct {
	Kind    string `json:"kind"`
	Code    int    `json:"code"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}
