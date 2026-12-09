// Package client is a small typed HTTP client for the flotilla API.
package client

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Orestmega/flotilla/pkg/api"
)

// Client talks to a flotilla API server.
type Client struct {
	base string
	http *http.Client
	// stream is used for long-lived requests (watch, logs) without a timeout.
	stream *http.Client
	token  func() string
	agent  string // User-Agent
}

// WithUserAgent sets the User-Agent header of every request. Agents use it
// so their routine calls stay out of the audit log.
func (c *Client) WithUserAgent(ua string) *Client {
	c.agent = ua
	return c
}

// WithToken makes the client authenticate with a bearer token. The function
// is called for every request so the token can change at runtime.
func (c *Client) WithToken(token func() string) *Client {
	c.token = token
	return c
}

// WithTLS sets how https servers are verified (e.g. pki.PinnedCA).
func (c *Client) WithTLS(cfg *tls.Config) *Client {
	if cfg == nil {
		return c
	}
	c.http.Transport = &http.Transport{TLSClientConfig: cfg, Proxy: http.ProxyFromEnvironment}
	c.stream.Transport = &http.Transport{TLSClientConfig: cfg, Proxy: http.ProxyFromEnvironment}
	return c
}

// WithStaticToken is WithToken for a fixed token. An empty token is ignored.
func (c *Client) WithStaticToken(token string) *Client {
	if token == "" {
		return c
	}
	return c.WithToken(func() string { return token })
}

func (c *Client) authorize(req *http.Request) {
	if c.agent != "" {
		req.Header.Set("User-Agent", c.agent)
	}
	if c.token != nil {
		if t := c.token(); t != "" {
			req.Header.Set("Authorization", "Bearer "+t)
		}
	}
}

// New creates a client for the server at base (e.g. http://127.0.0.1:7070).
func New(base string) *Client {
	return &Client{
		base:   strings.TrimRight(base, "/"),
		http:   &http.Client{Timeout: 15 * time.Second},
		stream: &http.Client{},
	}
}

// Server returns the base URL.
func (c *Client) Server() string { return c.base }

// APIError is returned for non-2xx responses.
type APIError struct {
	Code    int
	Reason  string
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("server returned %d %s", e.Code, e.Reason)
}

// IsNotFound reports whether err is a 404 from the server.
func IsNotFound(err error) bool { return hasCode(err, http.StatusNotFound) }

// IsConflict reports whether err is a 409 from the server.
func IsConflict(err error) bool { return hasCode(err, http.StatusConflict) }

func hasCode(err error, code int) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Code == code
}

// Do performs a JSON request. body and out may be nil.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.authorize(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeError(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func decodeError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var st api.Status
	if json.Unmarshal(b, &st) == nil && st.Message != "" {
		return &APIError{Code: resp.StatusCode, Reason: st.Reason, Message: st.Message}
	}
	return &APIError{Code: resp.StatusCode, Reason: http.StatusText(resp.StatusCode), Message: strings.TrimSpace(string(b))}
}

func resourcePath(resource string, parts ...string) string {
	p := "/api/v1/" + resource
	for _, part := range parts {
		p += "/" + url.PathEscape(part)
	}
	return p
}

// ListOptions filters list requests.
type ListOptions struct {
	LabelSelector string
	NodeName      string
}

// List fetches all objects of a resource into out (a *api.List[T]).
func (c *Client) List(ctx context.Context, resource string, opts ListOptions, out any) error {
	q := url.Values{}
	if opts.LabelSelector != "" {
		q.Set("labelSelector", opts.LabelSelector)
	}
	if opts.NodeName != "" {
		q.Set("nodeName", opts.NodeName)
	}
	path := resourcePath(resource)
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return c.Do(ctx, http.MethodGet, path, nil, out)
}

// Get fetches one object.
func (c *Client) Get(ctx context.Context, resource, name string, out any) error {
	return c.Do(ctx, http.MethodGet, resourcePath(resource, name), nil, out)
}

// Create creates an object.
func (c *Client) Create(ctx context.Context, resource string, obj, out any) error {
	return c.Do(ctx, http.MethodPost, resourcePath(resource), obj, out)
}

// Update replaces the spec, labels and annotations of an object.
func (c *Client) Update(ctx context.Context, resource, name string, obj, out any) error {
	return c.Do(ctx, http.MethodPut, resourcePath(resource, name), obj, out)
}

// UpdateStatus replaces the status of an object.
func (c *Client) UpdateStatus(ctx context.Context, resource, name string, obj, out any) error {
	return c.Do(ctx, http.MethodPut, resourcePath(resource, name, "status"), obj, out)
}

// Delete deletes an object. For pods, force skips graceful termination.
func (c *Client) Delete(ctx context.Context, resource, name string, force bool) error {
	path := resourcePath(resource, name)
	if force {
		path += "?force=true"
	}
	return c.Do(ctx, http.MethodDelete, path, nil, nil)
}

// Events lists events, optionally filtered by object.
func (c *Client) Events(ctx context.Context, kind, name string) ([]api.Event, error) {
	q := url.Values{}
	if kind != "" {
		q.Set("kind", kind)
	}
	if name != "" {
		q.Set("name", name)
	}
	var list api.List[api.Event]
	err := c.Do(ctx, http.MethodGet, "/api/v1/events?"+q.Encode(), nil, &list)
	return list.Items, err
}

// RecordEvent posts an event to the control plane.
func (c *Client) RecordEvent(ctx context.Context, ev api.Event) error {
	return c.Do(ctx, http.MethodPost, "/api/v1/events", ev, nil)
}

// Scale sets the replica count of a deployment.
func (c *Client) Scale(ctx context.Context, deployment string, replicas int) (*api.Deployment, error) {
	var d api.Deployment
	err := c.Do(ctx, http.MethodPost, resourcePath("deployments", deployment, "scale"), map[string]int{"replicas": replicas}, &d)
	return &d, err
}

// Rollback rolls a deployment back to a revision (0 = previous).
func (c *Client) Rollback(ctx context.Context, deployment string, revision int64) (*api.Deployment, error) {
	var d api.Deployment
	err := c.Do(ctx, http.MethodPost, resourcePath("deployments", deployment, "rollback"), map[string]int64{"toRevision": revision}, &d)
	return &d, err
}

// Restart triggers a rolling restart of a deployment.
func (c *Client) Restart(ctx context.Context, deployment string) (*api.Deployment, error) {
	var d api.Deployment
	err := c.Do(ctx, http.MethodPost, resourcePath("deployments", deployment, "restart"), nil, &d)
	return &d, err
}

// Logs opens a log stream of a pod. The caller must close the reader.
func (c *Client) Logs(ctx context.Context, pod string, follow bool, tail int) (io.ReadCloser, error) {
	q := url.Values{}
	q.Set("follow", strconv.FormatBool(follow))
	if tail >= 0 {
		q.Set("tail", strconv.Itoa(tail))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+resourcePath("pods", pod, "log")+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	c.authorize(req)
	resp, err := c.stream.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, decodeError(resp)
	}
	return resp.Body, nil
}

// Watch streams change events for the given kinds (all if empty). The
// channel is closed when the stream ends or ctx is cancelled; callers
// should re-list and watch again.
func (c *Client) Watch(ctx context.Context, kinds ...string) (<-chan api.WatchEvent, error) {
	q := url.Values{}
	if len(kinds) > 0 {
		q.Set("kind", strings.Join(kinds, ","))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/v1/watch?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	c.authorize(req)
	resp, err := c.stream.Do(req) //nolint:bodyclose // closed by the reader goroutine below
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, decodeError(resp)
	}
	ch := make(chan api.WatchEvent, 256)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var ev api.WatchEvent
			if err := json.Unmarshal([]byte(line[len("data: "):]), &ev); err != nil {
				continue
			}
			select {
			case ch <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}
