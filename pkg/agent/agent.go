// Package agent implements flotilla-agent, the node component (the
// equivalent of the kubelet). It registers its node, sends heartbeats,
// runs the pods bound to it as supervised OS processes and reports their
// status back to the control plane.
package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/internal/sysinfo"
	"github.com/Orestmega/flotilla/internal/version"
	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
	"github.com/Orestmega/flotilla/pkg/pki"
)

// Config configures an agent.
type Config struct {
	Server            string
	NodeName          string
	Labels            map[string]string
	CPU               api.CPU    // offered to apps; 0 = all cores
	Memory            api.Memory // offered to apps; 0 = all memory
	HostIP            string     // address the workloads are reachable on
	ListenAddr        string     // agent API (logs); port 0 picks a free port
	DataDir           string
	PortRangeStart    int
	PortRangeEnd      int
	HeartbeatInterval time.Duration
	ResyncInterval    time.Duration
	// Token returns the cluster token used to authenticate with the
	// control plane. The agent API requires the same token.
	Token func() string
	// CAHash pins the control plane's certificate authority
	// ("sha256:...") when Server is an https:// URL. Empty = trust the
	// system's certificate authorities (for a server with its own
	// publicly trusted certificate).
	CAHash string
}

func (c *Config) setDefaults() {
	if c.HostIP == "" {
		c.HostIP = "127.0.0.1"
	}
	if c.ListenAddr == "" {
		c.ListenAddr = net.JoinHostPort(c.HostIP, "0")
	}
	if c.Token == nil {
		c.Token = func() string { return "" }
	}
	if c.PortRangeStart == 0 {
		c.PortRangeStart, c.PortRangeEnd = 20000, 29999
	}
	if c.HeartbeatInterval == 0 {
		c.HeartbeatInterval = 3 * time.Second
	}
	if c.ResyncInterval == 0 {
		c.ResyncInterval = 5 * time.Second
	}
	machine := machineResources()
	if c.CPU == 0 {
		c.CPU = machine.CPU
	}
	if c.Memory == 0 {
		c.Memory = machine.Memory
	}
	if c.Memory == 0 {
		c.Memory = 4 << 30 // this system does not tell how much it has
	}
}

// machineResources returns what the whole computer has. The memory is 0 if
// it cannot be determined.
func machineResources() api.ResourceList {
	return api.ResourceList{CPU: api.CPU(runtime.NumCPU() * 1000), Memory: api.Memory(sysinfo.TotalMemory())}
}

// Agent runs pods on one node.
type Agent struct {
	cfg    Config
	client *client.Client
	log    *slog.Logger
	ports  *portAllocator
	logDir string
	addr   string // actual agent API address
	certFP string // fingerprint of the agent API certificate (HTTPS only)

	mu       sync.Mutex
	workers  map[string]*podWorker // by pod UID
	reported map[string]api.PodStatus

	logMu  sync.RWMutex
	logCut map[string]int64 // bytes removed from the front of a log, by pod name

	syncKick   chan struct{}
	statusKick chan struct{}
	wg         sync.WaitGroup
}

// New creates an agent.
func New(cfg Config, log *slog.Logger) (*Agent, error) {
	if cfg.NodeName == "" {
		return nil, errors.New("node name is required")
	}
	if cfg.Server == "" {
		return nil, errors.New("server address is required")
	}
	if cfg.DataDir == "" {
		return nil, errors.New("data directory is required")
	}
	cfg.setDefaults()
	logDir := filepath.Join(cfg.DataDir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	c := client.New(cfg.Server).WithToken(cfg.Token).WithUserAgent(AgentUserAgent + cfg.NodeName)
	if cfg.CAHash != "" {
		c.WithTLS(pki.PinnedCA(cfg.CAHash))
	}
	return &Agent{
		cfg:        cfg,
		client:     c,
		log:        log,
		ports:      newPortAllocator(cfg.PortRangeStart, cfg.PortRangeEnd),
		logDir:     logDir,
		workers:    map[string]*podWorker{},
		reported:   map[string]api.PodStatus{},
		logCut:     map[string]int64{},
		syncKick:   make(chan struct{}, 1),
		statusKick: make(chan struct{}, 1),
	}, nil
}

// Run runs the agent until ctx is cancelled, then stops all pods.
func (a *Agent) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", a.cfg.ListenAddr, err)
	}
	a.addr = ln.Addr().String()
	if a.secure() {
		// The control plane is reached over HTTPS, so the agent API (logs,
		// which carries the cluster token) is encrypted too. Its
		// certificate is pinned by the fingerprint reported in the node status.
		host, _, _ := net.SplitHostPort(a.addr)
		cert, fp, err := pki.SelfSigned(pki.Hosts(a.cfg.HostIP, host))
		if err != nil {
			_ = ln.Close()
			return fmt.Errorf("create agent certificate: %w", err)
		}
		a.certFP = fp
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	}
	srv := &http.Server{Handler: a.httpHandler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	a.log.Info("agent starting", "node", a.cfg.NodeName, "server", a.cfg.Server, "api", a.addr,
		"cpu", a.cfg.CPU.String(), "memory", a.cfg.Memory.String(), "data", a.cfg.DataDir)

	if err := a.register(ctx); err != nil {
		return err
	}

	loops := []func(context.Context){a.heartbeatLoop, a.statusLoop, a.watchLoop, a.metricsLoop}
	for _, loop := range loops {
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			loop(ctx)
		}()
	}

	ticker := time.NewTicker(a.cfg.ResyncInterval)
	defer ticker.Stop()
	a.sync(ctx)
	for {
		select {
		case <-ctx.Done():
			a.shutdown()
			a.wg.Wait()
			return nil
		case <-ticker.C:
			a.sync(ctx)
		case <-a.syncKick:
			a.sync(ctx)
		}
	}
}

func kick(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// ---------------------------------------------------------------- node registration

func (a *Agent) nodeStatus() api.NodeStatus {
	return api.NodeStatus{
		State:         api.NodeReady,
		Address:       a.addr,
		APICertSHA256: a.certFP,
		HostIP:        a.cfg.HostIP,
		Capacity:      api.ResourceList{CPU: a.cfg.CPU, Memory: a.cfg.Memory},
		Machine:       machineResources(),
		AgentVersion:  version.Version,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
	}
}

func (a *Agent) register(ctx context.Context) error {
	backoff := time.Second
	for {
		err := a.tryRegister(ctx)
		if err == nil {
			a.log.Info("node registered", "node", a.cfg.NodeName)
			return nil
		}
		a.log.Warn("register node failed, retrying", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 15*time.Second)
	}
}

func (a *Agent) tryRegister(ctx context.Context) error {
	node := &api.Node{
		Metadata: api.ObjectMeta{Name: a.cfg.NodeName, Labels: a.cfg.Labels},
		Status:   a.nodeStatus(),
	}
	err := a.client.Create(ctx, "nodes", node, nil)
	if err == nil {
		return a.heartbeat(ctx)
	}
	if !client.IsConflict(err) {
		return err
	}
	// The node already exists (agent restart): refresh labels and status.
	var cur api.Node
	if err := a.client.Get(ctx, "nodes", a.cfg.NodeName, &cur); err != nil {
		return err
	}
	if !api.JSONEqual(cur.Metadata.Labels, a.cfg.Labels) && a.cfg.Labels != nil {
		cur.Metadata.Labels = a.cfg.Labels
		if err := a.client.Update(ctx, "nodes", a.cfg.NodeName, &cur, nil); err != nil {
			return err
		}
	}
	return a.heartbeat(ctx)
}

func (a *Agent) heartbeat(ctx context.Context) error {
	node := &api.Node{Metadata: api.ObjectMeta{Name: a.cfg.NodeName}, Status: a.nodeStatus()}
	return a.client.UpdateStatus(ctx, "nodes", a.cfg.NodeName, node, nil)
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(a.cfg.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := a.heartbeat(ctx)
			if client.IsNotFound(err) {
				a.log.Warn("node object was deleted, registering again")
				err = a.tryRegister(ctx)
			}
			if err != nil && ctx.Err() == nil {
				a.log.Warn("heartbeat failed", "err", err)
			}
		}
	}
}

// watchLoop wakes up the sync loop whenever a pod changes.
func (a *Agent) watchLoop(ctx context.Context) {
	for ctx.Err() == nil {
		events, err := a.client.Watch(ctx, api.KindPod)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
				continue
			}
		}
		kick(a.syncKick) // we may have missed changes while disconnected
		for range events {
			kick(a.syncKick)
		}
	}
}

// ---------------------------------------------------------------- pod sync

// sync reconciles the processes running locally with the pods bound to this node.
func (a *Agent) sync(ctx context.Context) {
	var list api.List[*api.Pod]
	if err := a.client.List(ctx, "pods", client.ListOptions{NodeName: a.cfg.NodeName}, &list); err != nil {
		if ctx.Err() == nil {
			a.log.Warn("list pods failed", "err", err)
		}
		return
	}
	a.startAndStop(list.Items)
	a.removeLeftovers(ctx, list.Items)
}

// startAndStop makes the running processes match the pods of this node.
func (a *Agent) startAndStop(pods []*api.Pod) {
	a.mu.Lock()
	defer a.mu.Unlock()
	seen := map[string]bool{}
	for _, pod := range pods {
		uid := pod.Metadata.UID
		seen[uid] = true
		w := a.workers[uid]
		switch {
		case pod.IsTerminating():
			if w == nil {
				a.finalize(pod.Metadata.Name, uid)
			} else if !w.stopping {
				a.stopWorker(w, true)
			}
		case w == nil && !pod.IsTerminal():
			if err := a.startWorker(pod); err != nil {
				a.log.Error("start pod failed", "pod", pod.Metadata.Name, "err", err)
				a.event(pod.Metadata.Name, api.EventWarning, "FailedStart", err.Error())
			}
		}
	}
	for uid, w := range a.workers {
		if !seen[uid] && !w.stopping {
			// The pod object is gone (e.g. force-deleted): stop the process.
			a.stopWorker(w, false)
		}
	}
}

func (a *Agent) startWorker(pod *api.Pod) error {
	ports, err := a.allocatePorts(pod)
	if err != nil {
		return err
	}
	w := newPodWorker(pod, workerEnv{
		nodeName: a.cfg.NodeName,
		hostIP:   a.cfg.HostIP,
		ports:    ports,
		logPath:  a.logPath(pod.Metadata.Name),
		log:      a.log.With("pod", pod.Metadata.Name),
		onChange: func() { kick(a.statusKick) },
		event: func(typ, reason, msg string) {
			a.event(pod.Metadata.Name, typ, reason, msg)
		},
		prepare: func(ctx context.Context, logw io.Writer, setReason func(reason, msg string)) (*preparation, error) {
			return a.prepare(ctx, pod, logw, setReason)
		},
	})
	a.workers[pod.Metadata.UID] = w
	w.start()
	a.log.Info("starting pod", "pod", pod.Metadata.Name, "ports", ports)
	return nil
}

func (a *Agent) allocatePorts(pod *api.Pod) (map[string]int, error) {
	ports := map[string]int{}
	for _, p := range pod.Spec.Ports {
		var port int
		var err error
		if p.HostPort > 0 {
			if !a.ports.reserve(p.HostPort) {
				err = fmt.Errorf("host port %d is already in use", p.HostPort)
			}
			port = p.HostPort
		} else {
			port, err = a.ports.allocate()
		}
		if err != nil {
			for _, used := range ports {
				a.ports.release(used)
			}
			return nil, err
		}
		ports[p.Name] = port
	}
	return ports, nil
}

// AgentUserAgent prefixes the User-Agent of agent requests.
const AgentUserAgent = "flotilla-agent/"

// DrainDelay is how long a deleted pod keeps running before it is stopped.
// The pod has already left its services' endpoints; the delay lets every
// proxy learn that before the process goes away, so no request is sent to
// a dying instance (Kubernetes users add a preStop sleep for the same
// reason). It never exceeds the pod's grace period.
var DrainDelay = 2 * time.Second

// stopWorker stops a pod's process in the background. If finalize is set,
// the pod was deleted gracefully: the process gets DrainDelay to finish
// serving, and the pod object is deleted from the API once it has exited.
// Must be called with a.mu held.
func (a *Agent) stopWorker(w *podWorker, finalize bool) {
	w.stopping = true
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		if finalize {
			if d := min(DrainDelay, w.gracePeriod()); d > 0 {
				select {
				case <-time.After(d):
				case <-w.done: // exited on its own, or the agent is shutting down
				}
			}
		}
		w.stop()
		a.mu.Lock()
		delete(a.workers, w.pod.Metadata.UID)
		delete(a.reported, w.pod.Metadata.UID)
		a.mu.Unlock()
		for _, p := range w.env.ports {
			a.ports.release(p)
		}
		_ = os.RemoveAll(a.podScratchDir(w.pod.Metadata.UID)) // emptyDir volumes
		a.log.Info("pod stopped", "pod", w.pod.Metadata.Name)
		if finalize {
			a.finalize(w.pod.Metadata.Name, w.pod.Metadata.UID)
		}
	}()
}

// finalize removes a terminated pod from the API.
func (a *Agent) finalize(name, uid string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Guard against deleting a new pod that reuses the name.
	var cur api.Pod
	if err := a.client.Get(ctx, "pods", name, &cur); err != nil || cur.Metadata.UID != uid {
		return
	}
	if err := a.client.Delete(ctx, "pods", name, true); err != nil && !client.IsNotFound(err) {
		a.log.Warn("finalize pod failed", "pod", name, "err", err)
	}
}

// secure reports whether the agent talks to the control plane over HTTPS.
func (a *Agent) secure() bool { return strings.HasPrefix(strings.ToLower(a.cfg.Server), "https://") }

func (a *Agent) shutdown() {
	a.log.Info("stopping all pods")
	a.mu.Lock()
	var ws []*podWorker
	for _, w := range a.workers {
		ws = append(ws, w)
	}
	a.mu.Unlock()
	var wg sync.WaitGroup
	for _, w := range ws {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.stop()
		}()
	}
	wg.Wait()
}

// ---------------------------------------------------------------- status reporting

func (a *Agent) statusLoop(ctx context.Context) {
	ticker := time.NewTicker(a.cfg.ResyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.statusKick:
			// small delay to batch bursts of changes
			select {
			case <-time.After(100 * time.Millisecond):
			case <-ctx.Done():
				return
			}
		case <-ticker.C:
		}
		a.reportStatuses(ctx)
	}
}

func (a *Agent) reportStatuses(ctx context.Context) {
	type item struct {
		w  *podWorker
		st api.PodStatus
	}
	var todo []item
	a.mu.Lock()
	for uid, w := range a.workers {
		if w.stopping {
			continue
		}
		st := w.podStatus()
		if prev, ok := a.reported[uid]; ok && api.JSONEqual(prev, st) {
			continue
		}
		todo = append(todo, item{w, st})
	}
	a.mu.Unlock()

	for _, it := range todo {
		pod := &api.Pod{Metadata: api.ObjectMeta{Name: it.w.pod.Metadata.Name, UID: it.w.pod.Metadata.UID}, Status: it.st}
		err := a.client.UpdateStatus(ctx, "pods", pod.Metadata.Name, pod, nil)
		switch {
		case err == nil:
			a.mu.Lock()
			a.reported[it.w.pod.Metadata.UID] = it.st
			a.mu.Unlock()
		case client.IsNotFound(err), client.IsConflict(err):
			kick(a.syncKick) // the pod is gone or was replaced
		default:
			if ctx.Err() == nil {
				a.log.Warn("report pod status failed", "pod", pod.Metadata.Name, "err", err)
			}
		}
	}
}

func (a *Agent) event(pod, typ, reason, msg string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = a.client.RecordEvent(ctx, api.Event{
			InvolvedObject: api.ObjectReference{Kind: api.KindPod, Name: pod},
			Type:           typ,
			Reason:         reason,
			Message:        msg,
			Source:         "agent/" + a.cfg.NodeName,
		})
	}()
}
