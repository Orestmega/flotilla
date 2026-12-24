package agent

import (
	"bytes"
	"crypto/subtle"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	maxTailBytes = 2 << 20
	// maxLogBytes is how long a log may get before its older half is removed.
	maxLogBytes = 20 << 20
)

func (a *Agent) httpHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	mux.HandleFunc("GET /pods/{name}/log", a.handleLog)
	return a.requireToken(mux)
}

// requireToken protects the agent API with the cluster token (if one is set).
func (a *Agent) requireToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := a.cfg.Token()
		if want != "" && r.URL.Path != "/healthz" {
			got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// logPath is the file with the output of a pod.
func (a *Agent) logPath(pod string) string { return filepath.Join(a.logDir, pod+".log") }

// handleLog serves the log file of a pod: ?tail=N limits the output to the
// last N lines, ?follow=true keeps streaming new output.
func (a *Agent) handleLog(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.PathValue("name")) // no path traversal
	f, err := os.Open(a.logPath(name))
	if err != nil {
		http.Error(w, "no logs for pod "+name, http.StatusNotFound)
		return
	}
	defer f.Close()

	tail := -1
	if t := r.URL.Query().Get("tail"); t != "" {
		if n, err := strconv.Atoi(t); err == nil {
			tail = n
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	a.logMu.RLock()
	data, size, err := readTail(f, tail)
	pos := a.logCut[name] + size // counted from the first line that there ever was
	a.logMu.RUnlock()
	if err != nil {
		return
	}
	if _, err := w.Write(data); err != nil {
		return
	}
	if r.URL.Query().Get("follow") != "true" {
		return
	}
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	buf := make([]byte, 32*1024)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
		for {
			a.logMu.RLock()
			cut := a.logCut[name]
			n, err := f.ReadAt(buf, max(pos-cut, 0))
			a.logMu.RUnlock()
			if n > 0 {
				pos = max(pos, cut) + int64(n)
				if _, werr := w.Write(buf[:n]); werr != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			}
			if err != nil || n == 0 {
				break
			}
		}
	}
}

// readTail returns the last n lines of f (all if n < 0) and the size of the
// file.
func readTail(f *os.File, n int) (data []byte, size int64, err error) {
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	size = info.Size()
	start := int64(0)
	if size > maxTailBytes {
		start = size - maxTailBytes
	}
	data = make([]byte, size-start)
	if _, err := f.ReadAt(data, start); err != nil && err != io.EOF {
		return nil, 0, err
	}
	if start > 0 { // cut somewhere inside a line: begin with the next whole one
		data = data[bytes.IndexByte(data, '\n')+1:]
	}
	if n >= 0 {
		data = lastLines(data, n)
	}
	return data, size, nil
}

// trimLogs keeps the logs of running pods from filling the disk.
func (a *Agent) trimLogs() {
	a.mu.Lock()
	pods := make([]string, 0, len(a.workers))
	for _, w := range a.workers {
		pods = append(pods, w.pod.Metadata.Name)
	}
	a.mu.Unlock()
	for _, pod := range pods {
		if err := a.trimLog(pod, maxLogBytes); err != nil && !errors.Is(err, fs.ErrNotExist) {
			a.log.Debug("cannot shorten a log yet", "pod", pod, "err", err)
		}
	}
}

// trimLog removes the older half of a log that is longer than the limit. The
// app writes to the file itself, but always at the end, so this can be done
// while it runs: the newer half is copied to the front, and the file is cut
// off behind it. Only what the app writes in the instant between the last
// read and the cut is lost.
func (a *Agent) trimLog(pod string, limit int64) error {
	a.logMu.Lock() // nobody may read while the lines are moving
	defer a.logMu.Unlock()
	f, err := os.OpenFile(a.logPath(pod), os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= limit {
		return err
	}
	from := info.Size() - limit/2
	buf := make([]byte, 64<<10)
	n, _ := f.ReadAt(buf, from)
	from += int64(bytes.IndexByte(buf[:n], '\n') + 1) // begin with a whole line
	size, err := io.Copy(io.NewOffsetWriter(f, 0), io.NewSectionReader(f, from, limit))
	if err != nil {
		return err
	}
	if err := f.Truncate(size); err != nil {
		return err
	}
	a.logCut[pod] += from // whoever follows the log goes on at the right place
	return nil
}

func lastLines(data []byte, n int) []byte {
	if n == 0 {
		return nil
	}
	end := len(data)
	if end > 0 && data[end-1] == '\n' {
		end--
	}
	idx := end
	for i := 0; i < n; i++ {
		j := bytes.LastIndexByte(data[:idx], '\n')
		if j < 0 {
			return data
		}
		idx = j
	}
	return data[idx+1:]
}
