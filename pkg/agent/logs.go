package agent

import (
	"bytes"
	"crypto/subtle"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const maxTailBytes = 2 << 20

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
	offset, err := writeTail(w, f, tail)
	if err != nil {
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
			n, err := f.ReadAt(buf, offset)
			if n > 0 {
				offset += int64(n)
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

// writeTail writes the last n lines of f (all if n < 0) and returns the
// file offset reached.
func writeTail(w io.Writer, f *os.File, n int) (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	size := info.Size()
	start := int64(0)
	if size > maxTailBytes {
		start = size - maxTailBytes
	}
	data := make([]byte, size-start)
	if _, err := f.ReadAt(data, start); err != nil && err != io.EOF {
		return 0, err
	}
	if start > 0 { // cut somewhere inside a line: begin with the next whole one
		data = data[bytes.IndexByte(data, '\n')+1:]
	}
	if n >= 0 {
		data = lastLines(data, n)
	}
	_, err = w.Write(data)
	return size, err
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
