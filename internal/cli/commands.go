package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

func newLogsCommand(opts *rootOptions) *cobra.Command {
	var follow bool
	var tail int
	cmd := &cobra.Command{
		Use:     "logs POD",
		Short:   "Print the logs of a pod",
		Example: "  flotilla logs web-6d4f8-xk2lp -f --tail 50",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			name := strings.TrimPrefix(strings.TrimPrefix(args[0], "pod/"), "pods/")
			rc, err := opts.client().Logs(ctx, name, follow, tail)
			if err != nil {
				return err
			}
			defer rc.Close()
			_, err = io.Copy(cmd.OutOrStdout(), rc)
			if ctx.Err() != nil {
				return nil
			}
			return err
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "stream new log output")
	cmd.Flags().IntVar(&tail, "tail", -1, "number of recent lines to show (-1 = all)")
	return cmd
}

func newScaleCommand(opts *rootOptions) *cobra.Command {
	var replicas int
	cmd := &cobra.Command{
		Use:     "scale deployment/NAME --replicas N",
		Short:   "Change the number of replicas of a deployment",
		Example: "  flotilla scale deployment/web --replicas 5",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if replicas < 0 {
				return fmt.Errorf("--replicas is required and must be >= 0")
			}
			ri, name, err := parseTarget(args, "deployment")
			if err != nil {
				return err
			}
			if ri.Kind != api.KindDeployment {
				return fmt.Errorf("only deployments can be scaled")
			}
			if _, err := opts.client().Scale(cmd.Context(), name, replicas); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "deployment/%s scaled to %d\n", name, replicas)
			return nil
		},
	}
	cmd.Flags().IntVar(&replicas, "replicas", -1, "desired number of replicas")
	return cmd
}

func newRolloutCommand(opts *rootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rollout SUBCOMMAND",
		Short: "Manage the rollout of a deployment",
	}
	deploymentArg := func(args []string) (string, error) {
		ri, name, err := parseTarget(args, "deployment")
		if err != nil {
			return "", err
		}
		if ri.Kind != api.KindDeployment {
			return "", fmt.Errorf("rollout only supports deployments")
		}
		return name, nil
	}

	var timeout time.Duration
	status := &cobra.Command{
		Use:   "status deployment/NAME",
		Short: "Watch a rollout until it completes",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := deploymentArg(args)
			if err != nil {
				return err
			}
			return rolloutStatus(cmd, opts.client(), name, timeout)
		},
	}
	status.Flags().DurationVar(&timeout, "timeout", 5*time.Minute, "give up after this long")

	history := &cobra.Command{
		Use:   "history deployment/NAME",
		Short: "Show the revisions of a deployment",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := deploymentArg(args)
			if err != nil {
				return err
			}
			return rolloutHistory(cmd, opts.client(), name)
		},
	}

	var toRevision int64
	undo := &cobra.Command{
		Use:   "undo deployment/NAME [--to-revision N]",
		Short: "Roll back to a previous revision",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := deploymentArg(args)
			if err != nil {
				return err
			}
			if _, err := opts.client().Rollback(cmd.Context(), name, toRevision); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "deployment/%s rolled back\n", name)
			return nil
		},
	}
	undo.Flags().Int64Var(&toRevision, "to-revision", 0, "revision to roll back to (default: previous)")

	restart := &cobra.Command{
		Use:   "restart deployment/NAME",
		Short: "Restart all pods of a deployment with a rolling update",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := deploymentArg(args)
			if err != nil {
				return err
			}
			if _, err := opts.client().Restart(cmd.Context(), name); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "deployment/%s restarted\n", name)
			return nil
		},
	}
	cmd.AddCommand(status, history, undo, restart)
	return cmd
}

func rolloutStatus(cmd *cobra.Command, c *client.Client, name string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
	defer cancel()
	last := ""
	for {
		var d api.Deployment
		if err := c.Get(ctx, "deployments", name, &d); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("timed out waiting for rollout of deployment %q", name)
			}
			return err
		}
		want, s := d.DesiredReplicas(), d.Status
		var msg string
		done := false
		switch {
		case s.ObservedGeneration < d.Metadata.Generation:
			msg = "Waiting for deployment spec update to be observed..."
		case s.UpdatedReplicas < want:
			msg = fmt.Sprintf("Waiting for rollout to finish: %d out of %d new replicas have been updated...", s.UpdatedReplicas, want)
		case s.Replicas > s.UpdatedReplicas:
			msg = fmt.Sprintf("Waiting for rollout to finish: %d old replicas are pending termination...", s.Replicas-s.UpdatedReplicas)
		case s.ReadyReplicas < want:
			msg = fmt.Sprintf("Waiting for rollout to finish: %d of %d updated replicas are available...", s.ReadyReplicas, want)
		default:
			msg = fmt.Sprintf("deployment %q successfully rolled out (revision %d)", name, s.Revision)
			done = true
		}
		if msg != last {
			fmt.Fprintln(cmd.OutOrStdout(), msg)
			last = msg
		}
		if done {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for rollout of deployment %q", name)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func rolloutHistory(cmd *cobra.Command, c *client.Client, name string) error {
	var d api.Deployment
	if err := c.Get(cmd.Context(), "deployments", name, &d); err != nil {
		return err
	}
	var list api.List[*api.ReplicaSet]
	if err := c.List(cmd.Context(), "replicasets", client.ListOptions{}, &list); err != nil {
		return err
	}
	var rss []*api.ReplicaSet
	for _, rs := range list.Items {
		if ref := rs.Metadata.Owner(api.KindDeployment); ref != nil && ref.UID == d.Metadata.UID {
			rss = append(rss, rs)
		}
	}
	sort.Slice(rss, func(i, j int) bool { return api.Revision(rss[i]) < api.Revision(rss[j]) })
	fmt.Fprintf(cmd.OutOrStdout(), "deployment/%s\n", name)
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "REVISION\tREPLICASET\tREPLICAS\tCOMMAND\tCHANGE-CAUSE")
	for _, rs := range rss {
		rev := strconv.FormatInt(api.Revision(rs), 10)
		if api.Revision(rs) == d.Status.Revision {
			rev += " (current)"
		}
		cause := rs.Metadata.Annotations[api.AnnotationChangeCause]
		if cause == "" {
			cause = "<none>"
		}
		command := strings.Join(append(append([]string{}, rs.Spec.Template.Spec.Command...), rs.Spec.Template.Spec.Args...), " ")
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", rev, rs.Metadata.Name, rs.Spec.Replicas, summarizeText(command, 50), cause)
	}
	return w.Flush()
}

func summarizeText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

func newEventsCommand(opts *rootOptions) *cobra.Command {
	var forObj string
	cmd := &cobra.Command{
		Use:     "events [--for KIND/NAME]",
		Short:   "List recent cluster events",
		Example: "  flotilla events --for deployment/web",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			kind, name := "", ""
			if forObj != "" {
				ri, n, err := parseTarget([]string{forObj}, "")
				if err != nil {
					return err
				}
				kind, name = ri.Kind, n
			}
			evs, err := opts.client().Events(cmd.Context(), kind, name)
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
			fmt.Fprintln(w, "LAST SEEN\tTYPE\tREASON\tOBJECT\tMESSAGE")
			for _, e := range evs {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s/%s\t%s\n", humanAge(e.LastTimestamp), e.Type, e.Reason,
					strings.ToLower(e.InvolvedObject.Kind), e.InvolvedObject.Name, e.Message)
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&forObj, "for", "", "only events of this object, e.g. pod/web-abc")
	return cmd
}

func setUnschedulable(cmd *cobra.Command, c *client.Client, node string, value bool) error {
	var n api.Node
	if err := c.Get(cmd.Context(), "nodes", node, &n); err != nil {
		return err
	}
	if n.Spec.Unschedulable == value {
		return nil
	}
	n.Spec.Unschedulable = value
	return c.Update(cmd.Context(), "nodes", node, &n, nil)
}

func newCordonCommand(opts *rootOptions, cordon bool) *cobra.Command {
	use, short, verb := "cordon NODE", "Mark a node as unschedulable", "cordoned"
	if !cordon {
		use, short, verb = "uncordon NODE", "Mark a node as schedulable", "uncordoned"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := setUnschedulable(cmd, opts.client(), args[0], cordon); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "node/%s %s\n", args[0], verb)
			return nil
		},
	}
}

func newDrainCommand(opts *rootOptions) *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "drain NODE",
		Short: "Cordon a node and evict all its pods",
		Long:  "Cordon a node and gracefully delete all its pods. Pods owned by a deployment are recreated on other nodes.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c := opts.client()
			node := args[0]
			if err := setUnschedulable(cmd, c, node, true); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "node/%s cordoned\n", node)
			pods, err := listPods(cmd, c, client.ListOptions{NodeName: node})
			if err != nil {
				return err
			}
			for _, p := range pods {
				if err := c.Delete(cmd.Context(), "pods", p.Metadata.Name, false); err != nil && !client.IsNotFound(err) {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "evicting pod/%s\n", p.Metadata.Name)
			}
			deadline := time.Now().Add(timeout)
			for time.Now().Before(deadline) {
				left, err := listPods(cmd, c, client.ListOptions{NodeName: node})
				if err != nil {
					return err
				}
				if len(left) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "node/%s drained\n", node)
					return nil
				}
				time.Sleep(500 * time.Millisecond)
			}
			return fmt.Errorf("timed out waiting for pods to terminate on node %s", node)
		},
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 2*time.Minute, "how long to wait for pods to terminate")
	return cmd
}
