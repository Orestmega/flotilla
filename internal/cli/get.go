package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

type getOptions struct {
	output   string
	selector string
	watch    bool
}

func newGetCommand(opts *rootOptions) *cobra.Command {
	o := &getOptions{}
	cmd := &cobra.Command{
		Use:   "get RESOURCE [NAME...]",
		Short: "List resources",
		Long:  "List resources. RESOURCE is one of: nodes (no), pods (po), deployments (deploy), daemonsets (ds), replicasets (rs), services (svc), jobs, cronjobs (cj), autoscalers (hpa), configmaps (cm), secrets, ingresses (ing), notificationchannels, projects, all.",
		Example: `  flotilla get pods
  flotilla get pods -o wide -l app=web
  flotilla get deploy web -o yaml
  flotilla get pods -w`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c := opts.client()
			if args[0] == "all" {
				for i, r := range []string{"deployments", "daemonsets", "replicasets", "pods", "services", "jobs", "cronjobs", "ingresses"} {
					if i > 0 {
						fmt.Fprintln(cmd.OutOrStdout())
					}
					fmt.Fprintf(cmd.OutOrStdout(), "== %s ==\n", r)
					if err := runGet(cmd, c, o, r, nil); err != nil {
						return err
					}
				}
				return nil
			}
			if o.watch {
				return runWatch(cmd, c, o, args[0])
			}
			return runGet(cmd, c, o, args[0], args[1:])
		},
	}
	cmd.Flags().StringVarP(&o.output, "output", "o", "", "output format: wide, yaml, json, name")
	cmd.Flags().StringVarP(&o.selector, "selector", "l", "", "label selector, e.g. app=web,tier!=db")
	cmd.Flags().BoolVarP(&o.watch, "watch", "w", false, "watch for changes after listing")
	return cmd
}

// fetch loads objects of a resource, optionally by name.
func fetch(cmd *cobra.Command, c *client.Client, ri api.ResourceInfo, names []string, selector string) ([]api.Object, error) {
	if len(names) > 0 {
		out := make([]api.Object, 0, len(names))
		for _, n := range names {
			obj := ri.New()
			if err := c.Get(cmd.Context(), ri.Plural, n, obj); err != nil {
				return nil, err
			}
			out = append(out, obj)
		}
		return out, nil
	}
	var raw api.List[json.RawMessage]
	if err := c.List(cmd.Context(), ri.Plural, client.ListOptions{LabelSelector: selector}, &raw); err != nil {
		return nil, err
	}
	out := make([]api.Object, 0, len(raw.Items))
	for _, item := range raw.Items {
		obj := ri.New()
		if err := json.Unmarshal(item, obj); err != nil {
			return nil, err
		}
		out = append(out, obj)
	}
	return out, nil
}

func runGet(cmd *cobra.Command, c *client.Client, o *getOptions, resource string, names []string) error {
	ri, ok := api.LookupResource(resource)
	if !ok {
		return fmt.Errorf("unknown resource type %q", resource)
	}
	objs, err := fetch(cmd, c, ri, names, o.selector)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	switch o.output {
	case "json":
		return printJSON(out, objs, len(names) == 1)
	case "yaml":
		return printYAML(out, objs)
	case "name":
		for _, obj := range objs {
			fmt.Fprintf(out, "%s/%s\n", strings.ToLower(ri.Kind), obj.GetObjectMeta().Name)
		}
		return nil
	case "", "wide":
	default:
		return fmt.Errorf("unknown output format %q", o.output)
	}
	if len(objs) == 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "No %s found.\n", ri.Plural)
		return nil
	}
	var pods []*api.Pod
	if ri.Kind == api.KindNode {
		pods, _ = listPods(cmd, c, client.ListOptions{})
	}
	t := buildTable(ri.Kind, objs, o.output == "wide", pods)
	t.print(out, true)
	return nil
}

func runWatch(cmd *cobra.Command, c *client.Client, o *getOptions, resource string) error {
	ri, ok := api.LookupResource(resource)
	if !ok {
		return fmt.Errorf("unknown resource type %q", resource)
	}
	sel, err := api.ParseSelector(o.selector)
	if err != nil {
		return err
	}
	events, err := c.Watch(cmd.Context(), ri.Kind)
	if err != nil {
		return err
	}
	objs, err := fetch(cmd, c, ri, nil, o.selector)
	if err != nil {
		return err
	}
	wide := o.output == "wide"
	header := buildTable(ri.Kind, nil, wide, nil)
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, strings.Join(header.headers, "\t"))
	for _, row := range buildTable(ri.Kind, objs, wide, nil).rows {
		fmt.Fprintln(w, strings.Join(row, "\t"))
	}
	w.Flush()
	for ev := range events {
		obj := ri.New()
		if json.Unmarshal(ev.Object, obj) != nil || !sel.Matches(obj.GetObjectMeta().Labels) {
			continue
		}
		row := buildTable(ri.Kind, []api.Object{obj}, wide, nil).rows[0]
		if ev.Type == api.Deleted {
			row[len(header.headers)-1] += " (deleted)"
		}
		fmt.Fprintln(w, strings.Join(row, "\t"))
		w.Flush()
	}
	return nil
}

func listPods(cmd *cobra.Command, c *client.Client, opts client.ListOptions) ([]*api.Pod, error) {
	var list api.List[*api.Pod]
	err := c.List(cmd.Context(), "pods", opts, &list)
	return list.Items, err
}

// ---------------------------------------------------------------- tables

type table struct {
	headers []string
	rows    [][]string
}

func (t *table) print(out io.Writer, header bool) {
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	if header {
		fmt.Fprintln(w, strings.Join(t.headers, "\t"))
	}
	for _, r := range t.rows {
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	w.Flush()
}

func buildTable(kind string, objs []api.Object, wide bool, pods []*api.Pod) *table {
	if mt, ok := moreTable(kind, objs); ok {
		return mt
	}
	t := &table{}
	switch kind {
	case api.KindNode:
		t.headers = []string{"NAME", "STATUS", "CPU", "MEMORY", "PODS", "AGE"}
		if wide {
			t.headers = append(t.headers, "ADDRESS", "OS/ARCH", "VERSION", "LABELS")
		}
		for _, o := range objs {
			n := o.(*api.Node)
			var used api.ResourceList
			count := 0
			for _, p := range pods {
				if p.Spec.NodeName == n.Metadata.Name && !p.IsTerminal() {
					used = used.Add(p.Spec.Resources.Requests)
					count++
				}
			}
			status := string(n.Status.State)
			if n.Spec.Unschedulable {
				status += ",SchedulingDisabled"
			}
			row := []string{n.Metadata.Name, status,
				fmt.Sprintf("%s/%s", used.CPU, n.Status.Capacity.CPU),
				fmt.Sprintf("%s/%s", used.Memory.HumanString(), n.Status.Capacity.Memory.HumanString()),
				strconv.Itoa(count), humanAge(n.Metadata.CreationTimestamp)}
			if wide {
				row = append(row, n.Status.Address, n.Status.OS+"/"+n.Status.Arch, n.Status.AgentVersion, api.FormatLabels(n.Metadata.Labels))
			}
			t.rows = append(t.rows, row)
		}
	case api.KindPod:
		t.headers = []string{"NAME", "READY", "STATUS", "RESTARTS", "NODE", "AGE"}
		if wide {
			t.headers = append(t.headers, "PID", "ENDPOINTS", "MESSAGE")
		}
		for _, o := range objs {
			p := o.(*api.Pod)
			ready := "0/1"
			if p.IsReady() {
				ready = "1/1"
			}
			node := p.Spec.NodeName
			if node == "" {
				node = "<none>"
			}
			row := []string{p.Metadata.Name, ready, p.DisplayStatus(), strconv.Itoa(p.Status.RestartCount), node, humanAge(p.Metadata.CreationTimestamp)}
			if wide {
				pid := "-"
				if p.Status.PID > 0 {
					pid = strconv.Itoa(p.Status.PID)
				}
				row = append(row, pid, podEndpoints(p), p.Status.Message)
			}
			t.rows = append(t.rows, row)
		}
	case api.KindDeployment:
		t.headers = []string{"NAME", "READY", "UP-TO-DATE", "AVAILABLE", "AGE"}
		if wide {
			t.headers = append(t.headers, "REVISION", "STRATEGY", "SELECTOR")
		}
		for _, o := range objs {
			d := o.(*api.Deployment)
			want := d.DesiredReplicas()
			row := []string{d.Metadata.Name, fmt.Sprintf("%d/%d", d.Status.ReadyReplicas, want),
				strconv.Itoa(d.Status.UpdatedReplicas), strconv.Itoa(d.Status.ReadyReplicas), humanAge(d.Metadata.CreationTimestamp)}
			if wide {
				row = append(row, strconv.FormatInt(d.Status.Revision, 10), string(d.Spec.Strategy.Type), api.FormatLabels(d.Spec.Selector))
			}
			t.rows = append(t.rows, row)
		}
	case api.KindReplicaSet:
		t.headers = []string{"NAME", "DESIRED", "CURRENT", "READY", "REVISION", "AGE"}
		for _, o := range objs {
			rs := o.(*api.ReplicaSet)
			t.rows = append(t.rows, []string{rs.Metadata.Name, strconv.Itoa(rs.Spec.Replicas), strconv.Itoa(rs.Status.Replicas),
				strconv.Itoa(rs.Status.ReadyReplicas), strconv.FormatInt(api.Revision(rs), 10), humanAge(rs.Metadata.CreationTimestamp)})
		}
	case api.KindService:
		t.headers = []string{"NAME", "PORTS", "ENDPOINTS", "SELECTOR", "AGE"}
		for _, o := range objs {
			s := o.(*api.Service)
			var ports []string
			for _, p := range s.Spec.Ports {
				target := p.TargetPort
				if target == "" {
					target = "<first>"
				}
				ports = append(ports, fmt.Sprintf("%d->%s", p.Port, target))
			}
			eps := "<none>"
			if n := len(s.Status.Endpoints); n > 0 {
				var addrs []string
				for _, e := range s.Status.Endpoints {
					addrs = append(addrs, sortedValues(e.Addresses)...)
				}
				eps = summarize(addrs, 3)
			}
			t.rows = append(t.rows, []string{s.Metadata.Name, strings.Join(ports, ","), eps, api.FormatLabels(s.Spec.Selector), humanAge(s.Metadata.CreationTimestamp)})
		}
	}
	return t
}

func podEndpoints(p *api.Pod) string {
	if len(p.Status.Ports) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(p.Status.Ports))
	for k := range p.Status.Ports {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%s:%d", k, p.Status.HostIP, p.Status.Ports[k])
	}
	return strings.Join(parts, ",")
}

func sortedValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func summarize(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ",")
	}
	return fmt.Sprintf("%s + %d more", strings.Join(items[:max], ","), len(items)-max)
}

// ---------------------------------------------------------------- json/yaml

func printJSON(out io.Writer, objs []api.Object, single bool) error {
	var v any
	if single && len(objs) == 1 {
		v = objs[0]
	} else {
		v = map[string]any{"items": objs}
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(b))
	return err
}

func printYAML(out io.Writer, objs []api.Object) error {
	for i, obj := range objs {
		if i > 0 {
			fmt.Fprintln(out, "---")
		}
		b, err := yaml.Marshal(obj)
		if err != nil {
			return err
		}
		if _, err := out.Write(b); err != nil {
			return err
		}
	}
	return nil
}
