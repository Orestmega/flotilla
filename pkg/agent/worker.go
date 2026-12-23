package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/internal/proctree"
	"github.com/Orestmega/flotilla/pkg/api"
)

const (
	initialBackoff = time.Second
	maxBackoff     = 30 * time.Second
	// stableRun is how long a process must run to reset the crash backoff.
	stableRun = 10 * time.Second
)

type workerEnv struct {
	nodeName string
	hostIP   string
	ports    map[string]int
	logPath  string
	log      *slog.Logger
	onChange func()
	event    func(typ, reason, msg string)
	prepare  func(ctx context.Context, logw io.Writer, setReason func(reason, msg string)) (*preparation, error)
}

// podWorker supervises the process of one pod: it starts it, restarts it
// according to the restart policy with exponential backoff, runs liveness
// and readiness probes and keeps a status snapshot for reporting.
type podWorker struct {
	pod *api.Pod
	env workerEnv

	stopping bool // guarded by Agent.mu

	mu     sync.Mutex
	status api.PodStatus

	stopOnce sync.Once
	stopCh   chan struct{}
	done     chan struct{}
	oomCh    chan string
}

// signalOOM asks the worker to kill its process for exceeding the memory limit.
func (w *podWorker) signalOOM(msg string) {
	select {
	case w.oomCh <- msg:
	default:
	}
}

func newPodWorker(pod *api.Pod, env workerEnv) *podWorker {
	return &podWorker{
		pod:    pod,
		env:    env,
		status: api.PodStatus{Phase: api.PodPending, RestartCount: pod.Status.RestartCount},
		stopCh: make(chan struct{}),
		done:   make(chan struct{}),
		oomCh:  make(chan string, 1),
	}
}

func (w *podWorker) start() { go w.run() }

// stop terminates the process (gracefully, then forcefully) and waits.
func (w *podWorker) stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
	<-w.done
}

func (w *podWorker) podStatus() api.PodStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.status
	st.HostIP = w.env.hostIP
	st.Ports = w.env.ports
	return st
}

func (w *podWorker) update(fn func(st *api.PodStatus)) {
	w.mu.Lock()
	fn(&w.status)
	w.mu.Unlock()
	w.env.onChange()
}

func (w *podWorker) gracePeriod() time.Duration {
	return time.Duration(w.pod.Spec.TerminationGracePeriodSeconds) * time.Second
}

func (w *podWorker) run() {
	defer close(w.done)
	backoff := initialBackoff
	for {
		select {
		case <-w.stopCh:
			return
		default:
		}

		started := time.Now()
		end := w.runOnce()
		if end.stopped {
			return
		}

		policy := w.pod.Spec.RestartPolicy
		restart := policy == api.RestartAlways || (policy == api.RestartOnFailure && end.code != 0)
		if !restart {
			phase := api.PodSucceeded
			if end.code != 0 {
				phase = api.PodFailed
			}
			w.update(func(st *api.PodStatus) {
				st.Phase, st.Ready, st.PID = phase, false, 0
				st.LastExitCode = &end.code
				st.Reason, st.Message = "", cmp.Or(end.problem, fmt.Sprintf("process exited with code %d", end.code))
			})
			w.env.log.Info("pod finished", "phase", phase, "exitCode", end.code)
			return
		}

		if time.Since(started) > stableRun {
			backoff = initialBackoff
		}
		w.env.event(api.EventWarning, "BackOff", fmt.Sprintf("Process exited (%s, code %d), restarting in %s", end.reason, end.code, backoff))
		w.update(func(st *api.PodStatus) {
			st.Ready, st.PID = false, 0
			st.LastExitCode = &end.code
			st.Reason = "CrashLoopBackOff"
			st.Message = fmt.Sprintf("back-off %s restarting process (%s, exit code %d)", backoff, end.reason, end.code)
			if end.problem != "" {
				st.Reason, st.Message = "StartError", fmt.Sprintf("%s; next attempt in %s", end.problem, backoff)
			}
		})
		select {
		case <-w.stopCh:
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
		w.update(func(st *api.PodStatus) { st.RestartCount++ })
	}
}

// outcome is how one run of the process has ended.
type outcome struct {
	code    int
	reason  string // Exited, OOMKilled, LivenessProbeFailed or StartError
	problem string // why the process could not even start
	stopped bool   // the worker was asked to stop
}

// runOnce starts the process and waits for it to exit.
func (w *podWorker) runOnce() outcome {
	notStarted := func(err error) outcome {
		w.env.event(api.EventWarning, "FailedStart", err.Error())
		return outcome{code: -1, reason: "StartError", problem: err.Error()}
	}
	logf, err := os.OpenFile(w.env.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		w.env.log.Error("open log file", "err", err)
		return notStarted(fmt.Errorf("the log file cannot be written: %w", err))
	}
	defer logf.Close()

	var prep *preparation
	if w.env.prepare != nil {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-w.stopCh:
				cancel()
			case <-ctx.Done():
			}
		}()
		prep, err = w.env.prepare(ctx, logf, func(reason, msg string) {
			w.update(func(st *api.PodStatus) { st.Reason, st.Message = reason, msg })
		})
		cancel()
		if err != nil {
			select {
			case <-w.stopCh:
				return outcome{stopped: true}
			default:
			}
			fmt.Fprintf(logf, "[flotilla] cannot prepare the process: %v\n", err)
			return notStarted(err)
		}
	}

	cmd, vars, err := buildCommand(w.pod, w.env, prep)
	var tree *proctree.Tree
	if err == nil {
		cmd.Stdout, cmd.Stderr = logf, logf
		fmt.Fprintf(logf, "[flotilla] %s starting: %s\n", time.Now().Format(time.RFC3339), shownCommand(&w.pod.Spec))
		tree, err = proctree.Start(cmd)
	}
	if err != nil {
		fmt.Fprintf(logf, "[flotilla] failed to start process: %v\n", err)
		w.env.log.Warn("failed to start process", "err", err)
		return notStarted(err)
	}

	now := time.Now().UTC()
	w.update(func(st *api.PodStatus) {
		st.Phase = api.PodRunning
		st.PID = cmd.Process.Pid
		st.StartedAt = &now
		st.Reason, st.Message = "", ""
		st.Ready = w.pod.Spec.ReadinessProbe == nil
	})
	w.env.event(api.EventNormal, "Started", fmt.Sprintf("Started process (pid %d)", cmd.Process.Pid))

	defer tree.Close() // what the app has started ends with it

	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()

	probeCtx, cancelProbes := context.WithCancel(context.Background())
	defer cancelProbes()
	unhealthy := make(chan string, 1)
	w.startProbes(probeCtx, &runningApp{ports: w.env.ports, vars: vars, env: cmd.Env, dir: cmd.Dir}, unhealthy)

	select { // drop a stale OOM signal from the previous run
	case <-w.oomCh:
	default:
	}
	reason := "Exited"
	select {
	case <-exited:
	case msg := <-w.oomCh:
		reason = "OOMKilled"
		fmt.Fprintf(logf, "[flotilla] %s, killing process\n", msg)
		w.env.event(api.EventWarning, "OOMKilled", "Out of memory: "+msg+"; restarting")
		tree.Stop(w.gracePeriod())
		<-exited
	case msg := <-unhealthy:
		reason = "LivenessProbeFailed"
		fmt.Fprintf(logf, "[flotilla] liveness probe failed (%s), killing process\n", msg)
		w.env.event(api.EventWarning, "Unhealthy", "Liveness probe failed: "+msg+"; restarting")
		tree.Stop(w.gracePeriod())
		<-exited
	case <-w.stopCh:
		cancelProbes()
		tree.Stop(w.gracePeriod())
		<-exited
		fmt.Fprintf(logf, "[flotilla] %s process stopped\n", time.Now().Format(time.RFC3339))
		w.env.event(api.EventNormal, "Killing", "Stopped process")
		return outcome{stopped: true}
	}
	cancelProbes()
	code := exitCodeOf(waitErr)
	fmt.Fprintf(logf, "[flotilla] %s process exited with code %d\n", time.Now().Format(time.RFC3339), code)
	return outcome{code: code, reason: reason}
}

func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if code := ee.ExitCode(); code >= 0 {
			return code
		}
		return 137 // killed by a signal
	}
	return -1
}

// buildCommand prepares the exec.Cmd for a pod, including its environment.
// It also returns the variables that $(NAME) stands for.
func buildCommand(pod *api.Pod, env workerEnv, prep *preparation) (*exec.Cmd, map[string]string, error) {
	vars := map[string]string{
		"FLOTILLA_POD_NAME":  pod.Metadata.Name,
		"FLOTILLA_POD_UID":   pod.Metadata.UID,
		"FLOTILLA_NODE_NAME": env.nodeName,
		"FLOTILLA_HOST_IP":   env.hostIP,
		// Show output of Python programs in the logs right away instead of
		// buffering it (stdout is a file, not a terminal). Overridable.
		"PYTHONUNBUFFERED": "1",
	}
	for i, p := range pod.Spec.Ports {
		port := fmt.Sprint(env.ports[p.Name])
		vars["FLOTILLA_PORT_"+envName(p.Name)] = port
		if i == 0 {
			vars["PORT"] = port
		}
	}
	workDir := pod.Spec.WorkingDir
	if prep != nil {
		for k, v := range prep.env {
			vars[k] = v
		}
		workDir = prep.workDir
	}
	for _, e := range pod.Spec.Env {
		if e.ValueFrom == nil {
			vars[e.Name] = expandVars(e.Value, vars)
		}
	}

	argv := expandAll(append(append([]string{}, pod.Spec.Command...), pod.Spec.Args...), vars)
	cmd := exec.Command(argv[0], argv[1:]...)
	if cmd.Err != nil {
		return nil, nil, cmd.Err
	}
	cmd.Dir = workDir
	cmd.Env = inheritedEnv()
	for k, v := range vars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	return cmd, vars, nil
}

// inheritedEnv is what programs get from the agent's own environment:
// everything but its token. That one opens the whole cluster, and apps show
// their environment on error pages and in logs.
func inheritedEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.EqualFold(name, "FLOTILLA_TOKEN") // case does not matter on Windows
	})
}

// shownCommand is the command for the log, as it was written: with $(NAME)
// and not its value, which may come from a secret. Logs may be read by more
// people than secrets.
func shownCommand(spec *api.PodSpec) string {
	return strings.Join(append(append([]string{}, spec.Command...), spec.Args...), " ")
}

func envName(s string) string {
	return strings.ToUpper(strings.ReplaceAll(s, "-", "_"))
}

func expandAll(args []string, vars map[string]string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = expandVars(a, vars)
	}
	return out
}

// expandVars replaces $(NAME) with the value of NAME, Kubernetes style.
// Unknown references are left untouched and $$( escapes a literal "$(".
func expandVars(s string, vars map[string]string) string {
	if !strings.Contains(s, "$(") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '$' && i+1 < len(s) {
			if s[i+1] == '$' && i+2 < len(s) && s[i+2] == '(' {
				b.WriteString("$(")
				i += 2
				continue
			}
			if s[i+1] == '(' {
				if end := strings.IndexByte(s[i+2:], ')'); end >= 0 {
					name := s[i+2 : i+2+end]
					if v, ok := vars[name]; ok {
						b.WriteString(v)
						i += 2 + end
						continue
					}
				}
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
