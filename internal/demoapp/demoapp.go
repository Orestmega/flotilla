// Package demoapp is a tiny HTTP service built into the flotilla binary
// (`flotilla demo-app`). It lets new users try flotilla without writing any
// code. It reports which instance served the request and can simulate failures:
//
//	GET /          a small web page (JSON with ?format=json)
//	GET /healthz   200 while healthy, 500 after /sick was called
//	GET /sick      make /healthz fail (triggers a liveness restart)
//	GET /crash     exit with code 1 (triggers a restart with backoff)
package demoapp

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
)

var page = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>flotilla demo</title>
<style>
body{font-family:system-ui,sans-serif;background:#0d1117;color:#e6edf3;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}
.card{background:#161b22;border:1px solid #2a3240;border-radius:14px;padding:32px 40px;min-width:340px}
h1{margin:0 0 6px;font-size:22px} .muted{color:#8b949e} table{margin-top:16px;border-collapse:collapse}
td{padding:4px 14px 4px 0} td:first-child{color:#8b949e} code{font-size:15px}
.v{display:inline-block;background:#1f6feb33;color:#4f9cf9;border-radius:8px;padding:0 8px;font-weight:600}
</style></head><body><div class="card">
<h1>⛵ {{.Message}}</h1>
<div class="muted">Refresh the page: another instance may answer.</div>
<table>
<tr><td>Version</td><td><span class="v">{{.Version}}</span></td></tr>
<tr><td>Instance</td><td><code>{{.Pod}}</code></td></tr>
<tr><td>Computer</td><td><code>{{.Node}}</code></td></tr>
<tr><td>Requests served</td><td>{{.Requests}}</td></tr>
</table></div></body></html>`))

// Run starts the demo app with the given command line arguments.
func Run(args []string) error {
	fs := flag.NewFlagSet("demo-app", flag.ContinueOnError)
	crashAfter := fs.Duration("crash-after", 0, "exit with code 1 after this duration (simulates a crashing app)")
	startDelay := fs.Duration("start-delay", 0, "wait before listening (simulates slow startup)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	port := envOr("PORT", "8080")
	pod := envOr("FLOTILLA_POD_NAME", "local")
	node := envOr("FLOTILLA_NODE_NAME", "local")
	version := envOr("VERSION", "v1")
	message := envOr("MESSAGE", "Hello from flotilla!")

	var requests atomic.Int64
	var sick atomic.Bool

	if *crashAfter > 0 {
		go func() {
			time.Sleep(*crashAfter)
			log.Printf("simulated crash after %s", *crashAfter)
			os.Exit(1)
		}()
	}
	if *startDelay > 0 {
		log.Printf("warming up for %s", *startDelay)
		time.Sleep(*startDelay)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		data := map[string]any{"Message": message, "Version": version, "Pod": pod, "Node": node, "Requests": requests.Add(1)}
		log.Printf("%s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)
		if r.URL.Query().Get("format") == "json" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": message, "version": version, "pod": pod, "node": node, "requests": data["Requests"],
			})
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = page.Execute(w, data)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		if sick.Load() {
			http.Error(w, "unhealthy", http.StatusInternalServerError)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /sick", func(w http.ResponseWriter, _ *http.Request) {
		sick.Store(true)
		log.Printf("marked as unhealthy")
		fmt.Fprintln(w, "health check will now fail")
	})
	mux.HandleFunc("GET /crash", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "crashing")
		go func() {
			time.Sleep(100 * time.Millisecond)
			log.Printf("crash requested")
			os.Exit(1)
		}()
	})

	log.Printf("demo app %s listening on :%s (instance=%s computer=%s)", version, port, pod, node)
	srv := &http.Server{Addr: ":" + port, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-errCh:
		return err
	case sig := <-stop:
		// Finish the requests already in flight instead of cutting them off.
		log.Printf("received %v, finishing open requests", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
