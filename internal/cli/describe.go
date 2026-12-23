package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

func newDescribeCommand(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "describe RESOURCE NAME",
		Short: "Show details of a resource, including recent events",
		Example: `  flotilla describe deployment web
  flotilla describe pod/web-6d4f8-xk2lp`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ri, name, err := parseTarget(args, "")
			if err != nil {
				return err
			}
			c := opts.client()
			obj := ri.New()
			if err := c.Get(cmd.Context(), ri.Plural, name, obj); err != nil {
				return err
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			describe(cmd, c, w, obj)
			evs, err := c.Events(cmd.Context(), ri.Kind, name)
			if err == nil {
				printEvents(w, evs)
			}
			return w.Flush()
		},
	}
}

func kv(w io.Writer, key string, value any) {
	fmt.Fprintf(w, "%s:\t%v\n", key, value)
}

func describe(cmd *cobra.Command, c *client.Client, w io.Writer, obj api.Object) {
	m := obj.GetObjectMeta()
	kv(w, "Name", m.Name)
	kv(w, "Kind", obj.GetKind())
	kv(w, "Labels", api.FormatLabels(m.Labels))
	if len(m.Annotations) > 0 {
		kv(w, "Annotations", api.FormatLabels(m.Annotations))
	}
	kv(w, "Created", fmt.Sprintf("%s (%s ago)", m.CreationTimestamp.Local().Format("2006-01-02 15:04:05"), humanAge(m.CreationTimestamp)))
	for _, ref := range m.OwnerReferences {
		kv(w, "Controlled By", strings.ToLower(ref.Kind)+"/"+ref.Name)
	}
	if m.DeletionTimestamp != nil {
		kv(w, "Terminating Since", humanAge(*m.DeletionTimestamp)+" ago")
	}

	switch o := obj.(type) {
	case *api.Node:
		kv(w, "Status", o.Status.State)
		if o.Status.Message != "" {
			kv(w, "Message", o.Status.Message)
		}
		kv(w, "Unschedulable", o.Spec.Unschedulable)
		kv(w, "Agent Address", o.Status.Address)
		kv(w, "Host IP", o.Status.HostIP)
		kv(w, "OS/Arch", o.Status.OS+"/"+o.Status.Arch)
		kv(w, "Agent Version", o.Status.AgentVersion)
		kv(w, "Last Heartbeat", humanAge(o.Status.LastHeartbeat)+" ago")
		if total := o.Status.Machine; total != (api.ResourceList{}) { // older agents don't report it
			kv(w, "Machine", fmt.Sprintf("cpu=%s memory=%s", total.CPU, total.Memory.HumanString()))
		}
		kv(w, "Capacity", fmt.Sprintf("cpu=%s memory=%s (offered to apps)", o.Status.Capacity.CPU, o.Status.Capacity.Memory.HumanString()))
		pods, _ := listPods(cmd, c, client.ListOptions{NodeName: m.Name})
		var used api.ResourceList
		fmt.Fprintln(w, "Pods:")
		for _, p := range pods {
			if p.IsTerminal() {
				continue
			}
			used = used.Add(p.Spec.Resources.Requests)
			fmt.Fprintf(w, "  %s\tcpu=%s\tmemory=%s\t%s\n", p.Metadata.Name, p.Spec.Resources.Requests.CPU, p.Spec.Resources.Requests.Memory, p.DisplayStatus())
		}
		kv(w, "Allocated", fmt.Sprintf("cpu=%s (%d%%) memory=%s (%d%%)",
			used.CPU, percent(int64(used.CPU), int64(o.Status.Capacity.CPU)),
			used.Memory.HumanString(), percent(int64(used.Memory), int64(o.Status.Capacity.Memory))))
	case *api.Pod:
		node := o.Spec.NodeName
		if node == "" {
			node = "<none>"
		}
		kv(w, "Node", node)
		kv(w, "Status", o.DisplayStatus())
		if o.Status.Message != "" {
			kv(w, "Message", o.Status.Message)
		}
		kv(w, "Ready", o.IsReady())
		kv(w, "Restart Count", o.Status.RestartCount)
		if o.Status.LastExitCode != nil {
			kv(w, "Last Exit Code", *o.Status.LastExitCode)
		}
		if o.Status.PID > 0 {
			kv(w, "PID", o.Status.PID)
		}
		if o.Status.StartedAt != nil {
			kv(w, "Started", humanAge(*o.Status.StartedAt)+" ago")
		}
		kv(w, "Endpoints", podEndpoints(o))
		describePodSpec(w, &o.Spec)
	case *api.ReplicaSet:
		kv(w, "Revision", api.Revision(o))
		kv(w, "Selector", api.FormatLabels(o.Spec.Selector))
		kv(w, "Replicas", fmt.Sprintf("%d desired | %d current | %d ready", o.Spec.Replicas, o.Status.Replicas, o.Status.ReadyReplicas))
		describePodSpec(w, &o.Spec.Template.Spec)
	case *api.Deployment:
		s := o.Status
		kv(w, "Selector", api.FormatLabels(o.Spec.Selector))
		kv(w, "Replicas", fmt.Sprintf("%d desired | %d updated | %d total | %d ready | %d unavailable",
			o.DesiredReplicas(), s.UpdatedReplicas, s.Replicas, s.ReadyReplicas, s.UnavailableReplicas))
		kv(w, "Strategy", o.Spec.Strategy.Type)
		if ru := o.Spec.Strategy.RollingUpdate; ru != nil {
			kv(w, "Rolling Update", fmt.Sprintf("maxSurge=%s maxUnavailable=%s", ru.MaxSurge, ru.MaxUnavailable))
		}
		kv(w, "Revision", s.Revision)
		kv(w, "Rollout", s.Phase)
		kv(w, "Generation", fmt.Sprintf("%d (observed %d)", m.Generation, s.ObservedGeneration))
		describePodSpec(w, &o.Spec.Template.Spec)
	case *api.Service:
		kv(w, "Selector", api.FormatLabels(o.Spec.Selector))
		for _, p := range o.Spec.Ports {
			kv(w, "Port", fmt.Sprintf("%s %d -> %s", p.Key(), p.Port, p.TargetPort))
		}
		fmt.Fprintln(w, "Endpoints:")
		if len(o.Status.Endpoints) == 0 {
			fmt.Fprintln(w, "  <none>")
		}
		for _, e := range o.Status.Endpoints {
			fmt.Fprintf(w, "  %s\t%s\t%s\n", e.Pod, e.Node, strings.Join(sortedValues(e.Addresses), ","))
		}
	}
}

func describePodSpec(w io.Writer, s *api.PodSpec) {
	fmt.Fprintln(w, "Process:")
	kv(w, "  Command", strings.Join(append(append([]string{}, s.Command...), s.Args...), " "))
	if s.WorkingDir != "" {
		kv(w, "  Working Dir", s.WorkingDir)
	}
	kv(w, "  Restart Policy", s.RestartPolicy)
	req := s.Resources.Requests
	kv(w, "  Requests", fmt.Sprintf("cpu=%s memory=%s", req.CPU, req.Memory))
	if len(s.Ports) > 0 {
		var ports []string
		for _, p := range s.Ports {
			if p.HostPort > 0 {
				ports = append(ports, fmt.Sprintf("%s:%d", p.Name, p.HostPort))
			} else {
				ports = append(ports, p.Name+":<dynamic>")
			}
		}
		kv(w, "  Ports", strings.Join(ports, ", "))
	}
	if len(s.NodeSelector) > 0 {
		kv(w, "  Node Selector", api.FormatLabels(s.NodeSelector))
	}
	if len(s.Env) > 0 {
		var env []string
		for _, e := range s.Env {
			env = append(env, e.Name+"="+e.Value)
		}
		kv(w, "  Env", strings.Join(env, " "))
	}
	if p := s.LivenessProbe; p != nil {
		kv(w, "  Liveness", describeProbe(p))
	}
	if p := s.ReadinessProbe; p != nil {
		kv(w, "  Readiness", describeProbe(p))
	}
}

func describeProbe(p *api.Probe) string {
	var h string
	switch {
	case p.HTTPGet != nil:
		h = fmt.Sprintf("http-get :%s%s", p.HTTPGet.Port, p.HTTPGet.Path)
	case p.TCPSocket != nil:
		h = "tcp-socket :" + p.TCPSocket.Port
	case p.Exec != nil:
		h = "exec " + strings.Join(p.Exec.Command, " ")
	}
	return fmt.Sprintf("%s delay=%ds period=%ds timeout=%ds #success=%d #failure=%d",
		h, p.InitialDelaySeconds, p.PeriodSeconds, p.TimeoutSeconds, p.SuccessThreshold, p.FailureThreshold)
}

func printEvents(w io.Writer, evs []api.Event) {
	fmt.Fprintln(w, "Events:")
	if len(evs) == 0 {
		fmt.Fprintln(w, "  <none>")
		return
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].LastTimestamp.Before(evs[j].LastTimestamp) })
	if len(evs) > 20 {
		evs = evs[len(evs)-20:]
	}
	fmt.Fprintln(w, "  TYPE\tREASON\tAGE\tFROM\tMESSAGE")
	for _, e := range evs {
		age := humanAge(e.LastTimestamp)
		if e.Count > 1 {
			age = fmt.Sprintf("%s (x%d over %s)", age, e.Count, humanAge(e.FirstTimestamp))
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\n", e.Type, e.Reason, age, e.Source, e.Message)
	}
}

func percent(a, b int64) int64 {
	if b == 0 {
		return 0
	}
	return a * 100 / b
}
