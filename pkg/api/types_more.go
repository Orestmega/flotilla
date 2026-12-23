package api

import "time"

// Additional resource kinds.
const (
	KindJob                 = "Job"
	KindCronJob             = "CronJob"
	KindDaemonSet           = "DaemonSet"
	KindAutoscaler          = "Autoscaler"
	KindConfigMap           = "ConfigMap"
	KindSecret              = "Secret"
	KindIngress             = "Ingress"
	KindNotificationChannel = "NotificationChannel"
	KindProject             = "Project"
)

// LabelProject groups objects into a project (like a namespace, but names
// stay unique cluster-wide).
const LabelProject = "flotilla.io/project"

// ProjectOf returns the project an object belongs to ("" = none).
func ProjectOf(m *ObjectMeta) string { return m.Labels[LabelProject] }

// ---------------------------------------------------------------- pod spec extensions

// EnvVarSource takes a variable's value from a ConfigMap or Secret.
type EnvVarSource struct {
	ConfigMapKeyRef *KeyRef `json:"configMapKeyRef,omitempty"`
	SecretKeyRef    *KeyRef `json:"secretKeyRef,omitempty"`
}

// KeyRef selects one key of a ConfigMap or Secret.
type KeyRef struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

// EnvFromSource imports every key of a ConfigMap or Secret as variables.
type EnvFromSource struct {
	ConfigMapRef *NameRef `json:"configMapRef,omitempty"`
	SecretRef    *NameRef `json:"secretRef,omitempty"`
	Prefix       string   `json:"prefix,omitempty"`
}

// NameRef refers to an object by name.
type NameRef struct {
	Name string `json:"name"`
}

// Volume gives the process a directory. Its path is passed in the
// FLOTILLA_VOLUME_<NAME> environment variable. Exactly one source is set.
type Volume struct {
	Name string `json:"name"`
	// EmptyDir is a scratch directory deleted together with the pod.
	EmptyDir *EmptyDirSource `json:"emptyDir,omitempty"`
	// Persistent is a directory per app and computer that survives restarts,
	// updates and pod replacements.
	Persistent *PersistentSource `json:"persistent,omitempty"`
	// HostPath is an existing directory on the computer.
	HostPath string `json:"hostPath,omitempty"`
	// ConfigMap / Secret write each key as a file.
	ConfigMap string `json:"configMap,omitempty"`
	Secret    string `json:"secret,omitempty"`
}

// EmptyDirSource marks a scratch volume.
type EmptyDirSource struct{}

// PersistentSource marks a persistent volume.
type PersistentSource struct{}

// SourceSpec tells the agent where to fetch the program from.
type SourceSpec struct {
	Git *GitSource `json:"git,omitempty"`
}

// GitSource checks out a Git repository and runs the command inside it.
type GitSource struct {
	URL    string `json:"url"`
	Branch string `json:"branch,omitempty"`
	// Commit pins the exact revision. It is filled in by the control plane
	// (on create, on "pull latest" and when polling) so that every change
	// becomes a normal rolling update.
	Commit string `json:"commit,omitempty"`
	// Subdir is the folder inside the repository to run in.
	Subdir string `json:"subdir,omitempty"`
	// Build is a command run once per commit before starting, e.g. "npm install".
	Build string `json:"build,omitempty"`
	// PollIntervalSeconds > 0 makes flotilla deploy new commits automatically.
	PollIntervalSeconds int `json:"pollIntervalSeconds,omitempty"`
}

// ---------------------------------------------------------------- Job

// Job phases.
const (
	JobPending  = "Pending"
	JobRunning  = "Running"
	JobComplete = "Complete"
	JobFailed   = "Failed"
)

// Job runs pods until a number of them finish successfully.
type Job struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta `json:"metadata"`
	Spec     JobSpec    `json:"spec"`
	Status   JobStatus  `json:"status"`
}

// JobSpec is the desired state of a job.
type JobSpec struct {
	Template                PodTemplate `json:"template"`
	Completions             *int        `json:"completions,omitempty"`
	Parallelism             *int        `json:"parallelism,omitempty"`
	BackoffLimit            *int        `json:"backoffLimit,omitempty"`
	ActiveDeadlineSeconds   int         `json:"activeDeadlineSeconds,omitempty"`
	TTLSecondsAfterFinished *int        `json:"ttlSecondsAfterFinished,omitempty"`
}

// JobStatus is the observed state of a job.
type JobStatus struct {
	Phase          string     `json:"phase,omitempty"`
	Active         int        `json:"active"`
	Succeeded      int        `json:"succeeded"`
	Failed         int        `json:"failed"`
	StartTime      *time.Time `json:"startTime,omitempty"`
	CompletionTime *time.Time `json:"completionTime,omitempty"`
	Message        string     `json:"message,omitempty"`
}

func (*Job) GetKind() string              { return KindJob }
func (j *Job) GetObjectMeta() *ObjectMeta { return &j.Metadata }

// Finished reports whether the job completed or failed.
func (j *Job) Finished() bool { return j.Status.Phase == JobComplete || j.Status.Phase == JobFailed }

// ---------------------------------------------------------------- CronJob

// Concurrency policies of a cron job.
const (
	ConcurrencyAllow   = "Allow"
	ConcurrencyForbid  = "Forbid"
	ConcurrencyReplace = "Replace"
)

// CronJob creates jobs on a schedule.
type CronJob struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta    `json:"metadata"`
	Spec     CronJobSpec   `json:"spec"`
	Status   CronJobStatus `json:"status"`
}

// CronJobSpec is the desired state of a cron job.
type CronJobSpec struct {
	// Schedule in cron format ("*/5 * * * *") or a shortcut such as
	// "@daily", "@hourly" or "@every 10m". Times are in the server's local zone.
	Schedule                   string      `json:"schedule"`
	Suspend                    bool        `json:"suspend,omitempty"`
	ConcurrencyPolicy          string      `json:"concurrencyPolicy,omitempty"`
	SuccessfulJobsHistoryLimit *int        `json:"successfulJobsHistoryLimit,omitempty"`
	FailedJobsHistoryLimit     *int        `json:"failedJobsHistoryLimit,omitempty"`
	JobTemplate                JobTemplate `json:"jobTemplate"`
}

// JobTemplate is the blueprint of the jobs a cron job creates.
type JobTemplate struct {
	Metadata TemplateMeta `json:"metadata"`
	Spec     JobSpec      `json:"spec"`
}

// CronJobStatus is the observed state of a cron job.
type CronJobStatus struct {
	LastScheduleTime   *time.Time `json:"lastScheduleTime,omitempty"`
	LastSuccessfulTime *time.Time `json:"lastSuccessfulTime,omitempty"`
	NextScheduleTime   *time.Time `json:"nextScheduleTime,omitempty"`
	Active             []string   `json:"active,omitempty"`
	LastResult         string     `json:"lastResult,omitempty"`
	Message            string     `json:"message,omitempty"`
}

func (*CronJob) GetKind() string              { return KindCronJob }
func (c *CronJob) GetObjectMeta() *ObjectMeta { return &c.Metadata }

// ---------------------------------------------------------------- DaemonSet

// DaemonSet runs one pod on every (matching) computer.
type DaemonSet struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta      `json:"metadata"`
	Spec     DaemonSetSpec   `json:"spec"`
	Status   DaemonSetStatus `json:"status"`
}

// DaemonSetSpec is the desired state of a daemon set.
type DaemonSetSpec struct {
	Selector map[string]string `json:"selector,omitempty"`
	Template PodTemplate       `json:"template"`
}

// DaemonSetStatus is the observed state of a daemon set.
type DaemonSetStatus struct {
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	Desired            int   `json:"desired"`
	Current            int   `json:"current"`
	Ready              int   `json:"ready"`
	Updated            int   `json:"updated"`
}

func (*DaemonSet) GetKind() string              { return KindDaemonSet }
func (d *DaemonSet) GetObjectMeta() *ObjectMeta { return &d.Metadata }

// ---------------------------------------------------------------- Autoscaler

// Autoscaler changes the replicas of a deployment based on CPU or memory
// usage, like the Kubernetes HorizontalPodAutoscaler.
type Autoscaler struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta       `json:"metadata"`
	Spec     AutoscalerSpec   `json:"spec"`
	Status   AutoscalerStatus `json:"status"`
}

// AutoscalerSpec is the desired behaviour of an autoscaler.
type AutoscalerSpec struct {
	// Target is the name of the deployment to scale.
	Target      string `json:"target"`
	MinReplicas int    `json:"minReplicas,omitempty"`
	MaxReplicas int    `json:"maxReplicas"`
	// TargetCPUPercent is the desired average CPU usage in percent of the
	// pods' CPU request (or of one core if no request is set).
	TargetCPUPercent int `json:"targetCPUPercent,omitempty"`
	// TargetMemoryPercent is the desired average memory usage in percent of
	// the pods' memory request (or limit).
	TargetMemoryPercent int `json:"targetMemoryPercent,omitempty"`
}

// AutoscalerStatus is the observed state of an autoscaler.
type AutoscalerStatus struct {
	CurrentReplicas      int        `json:"currentReplicas"`
	DesiredReplicas      int        `json:"desiredReplicas"`
	CurrentCPUPercent    *int       `json:"currentCPUPercent,omitempty"`
	CurrentMemoryPercent *int       `json:"currentMemoryPercent,omitempty"`
	LastScaleTime        *time.Time `json:"lastScaleTime,omitempty"`
	Message              string     `json:"message,omitempty"`
}

func (*Autoscaler) GetKind() string              { return KindAutoscaler }
func (a *Autoscaler) GetObjectMeta() *ObjectMeta { return &a.Metadata }

// ---------------------------------------------------------------- ConfigMap & Secret

// ConfigMap holds configuration values for apps.
type ConfigMap struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta        `json:"metadata"`
	Data     map[string]string `json:"data,omitempty"`
}

func (*ConfigMap) GetKind() string              { return KindConfigMap }
func (c *ConfigMap) GetObjectMeta() *ObjectMeta { return &c.Metadata }

// Secret holds sensitive values. They are encrypted at rest.
type Secret struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta        `json:"metadata"`
	Data     map[string]string `json:"data,omitempty"`
	// Unreadable names the keys whose values cannot be decrypted, because
	// the key file was replaced. Lists show them empty; it is never stored.
	Unreadable []string `json:"unreadable,omitempty"`
}

func (*Secret) GetKind() string              { return KindSecret }
func (s *Secret) GetObjectMeta() *ObjectMeta { return &s.Metadata }

// ---------------------------------------------------------------- Ingress

// Ingress routes HTTP requests arriving at the gateway to services by host
// name and path.
type Ingress struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta  `json:"metadata"`
	Spec     IngressSpec `json:"spec"`
}

// IngressSpec lists routing rules.
type IngressSpec struct {
	Rules []IngressRule `json:"rules"`
}

// IngressRule matches a host name ("" or "*" = any; "*.example.com" = wildcard).
type IngressRule struct {
	Host  string        `json:"host,omitempty"`
	Paths []IngressPath `json:"paths"`
}

// IngressPath routes a path prefix to a service.
type IngressPath struct {
	Path    string `json:"path,omitempty"` // prefix, default "/"
	Service string `json:"service"`
	// Port is the service port name or number (default: the first port).
	Port string `json:"port,omitempty"`
	// StripPrefix removes Path before forwarding (/api/users -> /users).
	StripPrefix bool `json:"stripPrefix,omitempty"`
}

func (*Ingress) GetKind() string              { return KindIngress }
func (i *Ingress) GetObjectMeta() *ObjectMeta { return &i.Metadata }

// ---------------------------------------------------------------- notifications

// Notification channel types.
const (
	ChannelTelegram = "telegram"
	ChannelDiscord  = "discord"
	ChannelSlack    = "slack"
	ChannelWebhook  = "webhook"
)

// Notification event categories.
const (
	NotifyCrash    = "crash"    // a process crashed, failed its health check or ran out of memory
	NotifyNodeDown = "nodeDown" // a computer went offline
	NotifyDeploy   = "deploy"   // a rollout completed
	NotifyJob      = "job"      // a job failed
	NotifyScale    = "scale"    // the autoscaler changed the number of instances
)

// AllNotifyEvents lists every notification category.
var AllNotifyEvents = []string{NotifyCrash, NotifyNodeDown, NotifyDeploy, NotifyJob, NotifyScale}

// NotificationChannel sends alerts about cluster events to a chat or URL.
type NotificationChannel struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta                `json:"metadata"`
	Spec     NotificationChannelSpec   `json:"spec"`
	Status   NotificationChannelStatus `json:"status"`
}

// NotificationChannelSpec configures a channel. Secret fields are encrypted at rest.
type NotificationChannelSpec struct {
	Type           string   `json:"type"`
	URL            string   `json:"url,omitempty"` // discord / slack / webhook
	TelegramToken  string   `json:"telegramToken,omitempty"`
	TelegramChatID string   `json:"telegramChatID,omitempty"`
	Events         []string `json:"events,omitempty"`
	Disabled       bool     `json:"disabled,omitempty"`
}

// NotificationChannelStatus reports delivery results.
type NotificationChannelStatus struct {
	LastSent  *time.Time `json:"lastSent,omitempty"`
	LastError string     `json:"lastError,omitempty"`
}

func (*NotificationChannel) GetKind() string              { return KindNotificationChannel }
func (n *NotificationChannel) GetObjectMeta() *ObjectMeta { return &n.Metadata }

// ---------------------------------------------------------------- Project

// Project groups apps and other objects in the dashboard.
type Project struct {
	TypeMeta `json:",inline"`
	Metadata ObjectMeta  `json:"metadata"`
	Spec     ProjectSpec `json:"spec"`
}

// ProjectSpec describes a project.
type ProjectSpec struct {
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"`
}

func (*Project) GetKind() string              { return KindProject }
func (p *Project) GetObjectMeta() *ObjectMeta { return &p.Metadata }

// ---------------------------------------------------------------- metrics

// Usage is a resource usage sample.
type Usage struct {
	CPU    CPU    `json:"cpu"`
	Memory Memory `json:"memory"`
}

// MetricsReport is posted by agents every few seconds.
type MetricsReport struct {
	Node     string           `json:"node"`
	NodeUsed Usage            `json:"nodeUsed"`
	Pods     map[string]Usage `json:"pods"`
}

// MetricPoint is one sample of a time series.
type MetricPoint struct {
	Time   int64  `json:"t"` // unix seconds
	CPU    CPU    `json:"cpu"`
	Memory Memory `json:"memory"`
}
