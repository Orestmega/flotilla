package cli

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Orestmega/flotilla/pkg/api"
)

func newLogsCommand(opts *rootOptions) *cobra.Command {
	var follow bool
	var tail int
	cmd := &cobra.Command{
		Use:   "logs POD | deployment/NAME | daemonset/NAME | job/NAME",
		Short: "Print the logs of a pod or of all pods of an app",
		Long: `Print the logs of a pod, or of all pods of a deployment, daemon set or job
as one stream in which every line begins with the name of its pod.

With --follow, pods that start later (after an update, when the app is
scaled) join the stream by themselves.`,
		Example: "  flotilla logs web-6d4f8-xk2lp -f --tail 50\n" +
			"  flotilla logs deploy/web -f\n" +
			"  flotilla logs job/backup",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ri, name, err := parseTarget(args, "pod")
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			out := cmd.OutOrStdout()
			colors, restore := useColors(out)
			defer restore()

			switch ri.Kind {
			case api.KindPod:
				var rc io.ReadCloser
				if rc, err = opts.client().Logs(ctx, name, follow, tail); err == nil {
					defer rc.Close()
					_, err = io.Copy(out, rc)
				}
			case api.KindDeployment, api.KindDaemonSet, api.KindJob:
				p := &logPrinter{out: out, errOut: cmd.ErrOrStderr(), colors: colors}
				err = opts.client().WorkloadLogs(ctx, ri.Plural, name, follow, tail, p.print)
			default:
				return fmt.Errorf("%s have no logs, only pods, deployments, daemonsets and jobs do", ri.Plural)
			}
			if ctx.Err() != nil {
				return nil // Ctrl+C is the normal way to stop following
			}
			return err
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "stream new log output")
	cmd.Flags().IntVar(&tail, "tail", -1, "number of recent lines to show per pod (-1 = all)")
	return cmd
}

// podColors are the SGR codes that tell pods apart. Red is left out because
// it means trouble in most logs.
var podColors = []string{"36", "33", "32", "35", "34", "96", "93", "92", "95", "94"}

// logPrinter prints merged logs with the name of the pod in front of every line.
type logPrinter struct {
	out, errOut io.Writer
	colors      bool
	seen        map[string]string // pod -> color, in order of appearance
	width       int
}

func (p *logPrinter) print(e api.LogEntry) error {
	if e.Event == api.LogError { // not a line of the log, so it must not end up in a file
		_, err := fmt.Fprintf(p.errOut, "%s: %s\n", e.Pod, e.Message)
		return err
	}
	if e.Line == nil {
		return nil
	}
	p.width = max(p.width, len(e.Pod))
	prefix, line := fmt.Sprintf("%-*s |", p.width, e.Pod), *e.Line
	if p.colors {
		color, ok := p.seen[e.Pod]
		if !ok {
			if p.seen == nil {
				p.seen = map[string]string{}
			}
			color = podColors[len(p.seen)%len(podColors)]
			p.seen[e.Pod] = color
		}
		prefix = "\x1b[" + color + "m" + prefix + "\x1b[0m"
		// A progress bar rewrites its line; it would overwrite the prefix too.
		line = line[strings.LastIndexByte(line, '\r')+1:]
		if strings.Contains(line, "\x1b") {
			line += "\x1b[0m" // or its color would run into the next pod's line
		}
	}
	_, err := fmt.Fprintf(p.out, "%s %s\n", prefix, line)
	return err
}

// useColors reports whether w is a terminal that shows colors. restore undoes
// what had to be switched on for them.
func useColors(w io.Writer) (ok bool, restore func()) {
	f, isFile := w.(*os.File)
	if !isFile || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false, func() {}
	}
	return enableColors(f)
}
