package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Orestmega/flotilla/internal/proctree"
	"github.com/Orestmega/flotilla/internal/text"
	"github.com/Orestmega/flotilla/pkg/api"
)

// preparation is everything a process needs besides its own spec.
type preparation struct {
	env     map[string]string
	workDir string
}

// prepare resolves config/secret references, creates volumes and fetches the
// source code. It runs before every (re)start, so changed configuration is
// picked up on restart.
func (a *Agent) prepare(ctx context.Context, pod *api.Pod, logw io.Writer, setReason func(reason, msg string)) (*preparation, error) {
	spec := &pod.Spec
	p := &preparation{env: map[string]string{}, workDir: spec.WorkingDir}

	configs := map[string]map[string]string{}
	secrets := map[string]map[string]string{}
	load := func(kind, name string) (map[string]string, error) {
		cache := configs
		resource := "configmaps"
		if kind == api.KindSecret {
			cache, resource = secrets, "secrets"
		}
		if data, ok := cache[name]; ok {
			return data, nil
		}
		var data map[string]string
		if kind == api.KindSecret {
			var s api.Secret
			if err := a.client.Get(ctx, resource, name, &s); err != nil {
				return nil, fmt.Errorf("secret %q: %w", name, err)
			}
			data = s.Data
		} else {
			var c api.ConfigMap
			if err := a.client.Get(ctx, resource, name, &c); err != nil {
				return nil, fmt.Errorf("config map %q: %w", name, err)
			}
			data = c.Data
		}
		cache[name] = data
		return data, nil
	}

	for _, ef := range spec.EnvFrom {
		kind, name := api.KindConfigMap, ""
		if ef.ConfigMapRef != nil {
			name = ef.ConfigMapRef.Name
		} else if ef.SecretRef != nil {
			kind, name = api.KindSecret, ef.SecretRef.Name
		}
		data, err := load(kind, name)
		if err != nil {
			return nil, err
		}
		for k, v := range data {
			if envNameOK(ef.Prefix + k) {
				p.env[ef.Prefix+k] = v
			}
		}
	}
	for _, e := range spec.Env {
		if e.ValueFrom == nil {
			continue
		}
		kind, ref := api.KindConfigMap, e.ValueFrom.ConfigMapKeyRef
		if ref == nil {
			kind, ref = api.KindSecret, e.ValueFrom.SecretKeyRef
		}
		data, err := load(kind, ref.Name)
		if err != nil {
			return nil, err
		}
		v, ok := data[ref.Key]
		if !ok {
			return nil, fmt.Errorf("key %q not found in %s %q", ref.Key, strings.ToLower(kind), ref.Name)
		}
		p.env[e.Name] = v
	}

	for _, vol := range spec.Volumes {
		dir, err := a.volumeDir(pod, vol)
		if err != nil {
			return nil, fmt.Errorf("volume %q: %w", vol.Name, err)
		}
		switch {
		case vol.ConfigMap != "" || vol.Secret != "":
			kind, name := api.KindConfigMap, vol.ConfigMap
			if vol.Secret != "" {
				kind, name = api.KindSecret, vol.Secret
			}
			data, err := load(kind, name)
			if err != nil {
				return nil, err
			}
			for k, v := range data {
				if err := os.WriteFile(filepath.Join(dir, filepath.Base(k)), []byte(v), 0o600); err != nil {
					return nil, err
				}
			}
		}
		p.env["FLOTILLA_VOLUME_"+envName(vol.Name)] = dir
	}

	if src := spec.Source; src != nil && src.Git != nil {
		setReason("Preparing", "fetching source code from Git")
		repo, err := a.checkout(ctx, src.Git, logw)
		if err != nil {
			return nil, err
		}
		root := repo
		if src.Git.Subdir != "" {
			root = filepath.Join(repo, filepath.FromSlash(src.Git.Subdir))
		}
		if p.workDir == "" {
			p.workDir = root
		} else if !filepath.IsAbs(p.workDir) {
			p.workDir = filepath.Join(root, p.workDir)
		}
		if src.Git.Build != "" {
			setReason("Preparing", "building: "+src.Git.Build)
			if err := a.build(ctx, root, src.Git, logw); err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

func envNameOK(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		letter := r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
		digit := i > 0 && r >= '0' && r <= '9'
		if !letter && !digit {
			return false
		}
	}
	return true
}

// appName is the name persistent volumes are grouped by.
func appName(pod *api.Pod) string {
	for _, k := range []string{"cronjob-name", "app", "job-name"} {
		if v := pod.Metadata.Labels[k]; v != "" {
			return v
		}
	}
	return pod.Metadata.Name
}

func (a *Agent) volumeDir(pod *api.Pod, vol api.Volume) (string, error) {
	var dir string
	switch {
	case vol.HostPath != "":
		info, err := os.Stat(vol.HostPath)
		if err != nil {
			return "", fmt.Errorf("host path: %w", err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("host path %s is not a directory", vol.HostPath)
		}
		return vol.HostPath, nil
	case vol.Persistent != nil:
		dir = filepath.Join(a.cfg.DataDir, "volumes", safeName(appName(pod)), vol.Name)
	default: // emptyDir, configMap, secret: scratch space of this pod
		dir = filepath.Join(a.podScratchDir(pod.Metadata.UID), vol.Name)
	}
	return dir, os.MkdirAll(dir, 0o755)
}

func (a *Agent) podScratchDir(uid string) string {
	return filepath.Join(a.cfg.DataDir, "pods", safeName(uid))
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == '.' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, s)
}

// ---------------------------------------------------------------- git

var repoLocks sync.Map // dir -> *sync.Mutex

func lockDir(dir string) func() {
	m, _ := repoLocks.LoadOrStore(dir, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// gitPatience is how long git waits for a server that sends nothing. A large
// repository may take longer, as long as it is coming in.
var gitPatience = time.Minute

func runLogged(ctx context.Context, logw io.Writer, dir string, name string, args ...string) error {
	fmt.Fprintf(logw, "[flotilla] $ %s %s\n", name, text.HideCredentials(strings.Join(args, " ")))
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = logw, logw
	seconds := strconv.Itoa(int(gitPatience.Seconds()))
	cmd.Env = append(inheritedEnv(), "GIT_TERMINAL_PROMPT=0", "GIT_HTTP_LOW_SPEED_LIMIT=1", "GIT_HTTP_LOW_SPEED_TIME="+seconds)
	if err := proctree.Run(ctx, cmd); err != nil {
		if _, lookErr := exec.LookPath(name); lookErr != nil {
			return fmt.Errorf("%s is not installed on computer %s", name, hostnameOr("this computer"))
		}
		return fmt.Errorf("%s %s failed: %w", name, args[0], err)
	}
	return nil
}

func hostnameOr(def string) string {
	if h, err := os.Hostname(); err == nil {
		return h
	}
	return def
}

// checkout returns a directory with the requested revision of the repository.
func (a *Agent) checkout(ctx context.Context, g *api.GitSource, logw io.Writer) (string, error) {
	sum := sha256.Sum256([]byte(g.URL))
	base := filepath.Join(a.cfg.DataDir, "sources", hex.EncodeToString(sum[:6]))
	rev := g.Commit
	if rev == "" {
		rev = "branch-" + safeName(g.Branch)
	}
	dir := filepath.Join(base, safeName(rev))
	unlock := lockDir(dir)
	defer unlock()

	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		if g.Commit == "" { // follow the branch
			if err := runLogged(ctx, logw, dir, "git", "pull", "--ff-only"); err != nil {
				return "", err
			}
		}
		return dir, nil
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	tmp := dir + ".tmp"
	_ = os.RemoveAll(tmp)
	args := []string{"clone", "--quiet"}
	if g.Branch != "" {
		args = append(args, "--branch", g.Branch)
	}
	args = append(args, "--", g.URL, tmp)
	if err := runLogged(ctx, logw, base, "git", args...); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if g.Commit != "" {
		if err := runLogged(ctx, logw, tmp, "git", "checkout", "--quiet", g.Commit); err != nil {
			_ = os.RemoveAll(tmp)
			return "", err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		return "", err
	}
	return dir, nil
}

// build runs the build command once per checked-out revision.
func (a *Agent) build(ctx context.Context, dir string, g *api.GitSource, logw io.Writer) error {
	unlock := lockDir(dir + "#build")
	defer unlock()
	marker := filepath.Join(dir, ".flotilla-built")
	if b, err := os.ReadFile(marker); err == nil && string(b) == g.Build {
		return nil
	}
	shell, flag := "sh", "-c"
	if runtime.GOOS == "windows" {
		shell, flag = "cmd", "/C"
	}
	if err := runLogged(ctx, logw, dir, shell, flag, g.Build); err != nil {
		return fmt.Errorf("build command failed: %w", err)
	}
	return os.WriteFile(marker, []byte(g.Build), 0o644)
}
