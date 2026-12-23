package cli

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Orestmega/flotilla/internal/text"
	"github.com/Orestmega/flotilla/pkg/api"
)

// moreTable renders the newer resource kinds.
func moreTable(kind string, objs []api.Object) (*table, bool) {
	t := &table{}
	switch kind {
	case api.KindJob:
		t.headers = []string{"NAME", "STATUS", "COMPLETIONS", "DURATION", "AGE"}
		for _, o := range objs {
			j := o.(*api.Job)
			dur := "-"
			if s := j.Status.StartTime; s != nil {
				end := time.Now()
				if c := j.Status.CompletionTime; c != nil {
					end = *c
				}
				dur = humanDuration(end.Sub(*s))
			}
			phase := j.Status.Phase
			if phase == "" {
				phase = api.JobPending
			}
			t.rows = append(t.rows, []string{j.Metadata.Name, phase, fmt.Sprintf("%d/%d", j.Status.Succeeded, *j.Spec.Completions), dur, humanAge(j.Metadata.CreationTimestamp)})
		}
	case api.KindCronJob:
		t.headers = []string{"NAME", "SCHEDULE", "SUSPEND", "ACTIVE", "LAST RUN", "NEXT RUN", "AGE"}
		for _, o := range objs {
			c := o.(*api.CronJob)
			last, next := "-", "-"
			if c.Status.LastScheduleTime != nil {
				last = humanAge(*c.Status.LastScheduleTime) + " ago"
			}
			if c.Status.NextScheduleTime != nil {
				next = "in " + humanDuration(time.Until(*c.Status.NextScheduleTime))
			}
			t.rows = append(t.rows, []string{c.Metadata.Name, c.Spec.Schedule, strconv.FormatBool(c.Spec.Suspend), strconv.Itoa(len(c.Status.Active)), last, next, humanAge(c.Metadata.CreationTimestamp)})
		}
	case api.KindDaemonSet:
		t.headers = []string{"NAME", "DESIRED", "CURRENT", "READY", "UP-TO-DATE", "NODE SELECTOR", "AGE"}
		for _, o := range objs {
			d := o.(*api.DaemonSet)
			sel := api.FormatLabels(d.Spec.Template.Spec.NodeSelector)
			t.rows = append(t.rows, []string{d.Metadata.Name, strconv.Itoa(d.Status.Desired), strconv.Itoa(d.Status.Current), strconv.Itoa(d.Status.Ready), strconv.Itoa(d.Status.Updated), sel, humanAge(d.Metadata.CreationTimestamp)})
		}
	case api.KindAutoscaler:
		t.headers = []string{"NAME", "TARGET", "CPU", "MEMORY", "MIN", "MAX", "REPLICAS", "AGE"}
		for _, o := range objs {
			a := o.(*api.Autoscaler)
			pct := func(cur *int, target int) string {
				if target == 0 {
					return "-"
				}
				c := "?"
				if cur != nil {
					c = strconv.Itoa(*cur)
				}
				return fmt.Sprintf("%s%%/%d%%", c, target)
			}
			t.rows = append(t.rows, []string{a.Metadata.Name, "deployment/" + a.Spec.Target, pct(a.Status.CurrentCPUPercent, a.Spec.TargetCPUPercent),
				pct(a.Status.CurrentMemoryPercent, a.Spec.TargetMemoryPercent), strconv.Itoa(a.Spec.MinReplicas), strconv.Itoa(a.Spec.MaxReplicas),
				strconv.Itoa(a.Status.CurrentReplicas), humanAge(a.Metadata.CreationTimestamp)})
		}
	case api.KindConfigMap, api.KindSecret:
		t.headers = []string{"NAME", "KEYS", "AGE"}
		for _, o := range objs {
			var data map[string]string
			if c, ok := o.(*api.ConfigMap); ok {
				data = c.Data
			} else {
				data = o.(*api.Secret).Data
			}
			keys := make([]string, 0, len(data))
			for k := range data {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			t.rows = append(t.rows, []string{o.GetObjectMeta().Name, summarize(keys, 4), humanAge(o.GetObjectMeta().CreationTimestamp)})
		}
	case api.KindIngress:
		t.headers = []string{"NAME", "ROUTES", "AGE"}
		for _, o := range objs {
			ing := o.(*api.Ingress)
			var routes []string
			for _, r := range ing.Spec.Rules {
				host := r.Host
				if host == "" {
					host = "*"
				}
				for _, p := range r.Paths {
					routes = append(routes, fmt.Sprintf("%s%s->%s", host, p.Path, p.Service))
				}
			}
			t.rows = append(t.rows, []string{ing.Metadata.Name, summarize(routes, 3), humanAge(ing.Metadata.CreationTimestamp)})
		}
	case api.KindNotificationChannel:
		t.headers = []string{"NAME", "TYPE", "EVENTS", "LAST SENT", "LAST ERROR"}
		for _, o := range objs {
			n := o.(*api.NotificationChannel)
			last := "-"
			if n.Status.LastSent != nil {
				last = humanAge(*n.Status.LastSent) + " ago"
			}
			t.rows = append(t.rows, []string{n.Metadata.Name, n.Spec.Type, strings.Join(n.Spec.Events, ","), last, n.Status.LastError})
		}
	case api.KindProject:
		t.headers = []string{"NAME", "DESCRIPTION", "AGE"}
		for _, o := range objs {
			p := o.(*api.Project)
			t.rows = append(t.rows, []string{p.Metadata.Name, p.Spec.Description, humanAge(p.Metadata.CreationTimestamp)})
		}
	case api.KindRole:
		t.headers = []string{"NAME", "BUILT-IN", "RULES", "DESCRIPTION", "AGE"}
		for _, o := range objs {
			r := o.(*api.Role)
			builtin := "no"
			if r.Metadata.Labels[api.LabelBuiltin] == "true" {
				builtin = "yes"
			}
			t.rows = append(t.rows, []string{r.Metadata.Name, builtin, strconv.Itoa(len(r.Spec.Rules)), text.Shorten(r.Spec.Description, 60), humanAge(r.Metadata.CreationTimestamp)})
		}
	case api.KindRoleBinding:
		t.headers = []string{"NAME", "ROLE", "WHERE", "SUBJECTS", "AGE"}
		for _, o := range objs {
			b := o.(*api.RoleBinding)
			where := "cluster"
			if b.Spec.Project != "" {
				where = "project " + b.Spec.Project
			}
			subjects := make([]string, 0, len(b.Spec.Subjects))
			for _, s := range b.Spec.Subjects {
				subjects = append(subjects, strings.ToLower(s.Kind)+"/"+s.Name)
			}
			t.rows = append(t.rows, []string{b.Metadata.Name, b.Spec.Role, where, summarize(subjects, 3), humanAge(b.Metadata.CreationTimestamp)})
		}
	default:
		return nil, false
	}
	return t, true
}

func newTopCommand(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "top [pods|nodes]",
		Short: "Show current CPU and memory usage",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var m struct {
				Pods  map[string]api.Usage `json:"pods"`
				Nodes map[string]api.Usage `json:"nodes"`
			}
			if err := opts.client().Do(cmd.Context(), http.MethodGet, "/api/v1/metrics", nil, &m); err != nil {
				return err
			}
			data, label := m.Pods, "POD"
			if len(args) == 1 && strings.HasPrefix(args[0], "no") {
				data, label = m.Nodes, "NODE"
			}
			names := make([]string, 0, len(data))
			for n := range data {
				names = append(names, n)
			}
			sort.Strings(names)
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
			fmt.Fprintf(w, "%s\tCPU\tMEMORY\n", label)
			for _, n := range names {
				u := data[n]
				fmt.Fprintf(w, "%s\t%s\t%s\n", n, u.CPU, u.Memory.HumanString())
			}
			return w.Flush()
		},
	}
}

func newTriggerCommand(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:     "trigger cronjob/NAME",
		Short:   "Run a cron job now",
		Example: "  flotilla trigger cronjob/backup",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ri, name, err := parseTarget(args, "cronjob")
			if err != nil {
				return err
			}
			if ri.Kind != api.KindCronJob {
				return fmt.Errorf("only cron jobs can be triggered")
			}
			var out map[string]string
			if err := opts.client().Do(cmd.Context(), http.MethodPost, "/api/v1/cronjobs/"+name+"/run", nil, &out); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "job/%s started\n", out["job"])
			return nil
		},
	}
}

func newPullCommand(opts *rootOptions) *cobra.Command {
	return &cobra.Command{
		Use:     "pull deployment/NAME",
		Short:   "Deploy the newest Git commit of an app",
		Example: "  flotilla pull deploy/site",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, name, err := parseTarget(args, "deployment")
			if err != nil {
				return err
			}
			var out map[string]string
			if err := opts.client().Do(cmd.Context(), http.MethodPost, "/api/v1/deployments/"+name+"/pull", nil, &out); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "deployment/%s at commit %s\n", name, out["commit"])
			return nil
		},
	}
}
