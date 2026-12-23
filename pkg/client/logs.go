package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Orestmega/flotilla/pkg/api"
)

// WorkloadLogs reads the logs of all instances of a workload as one stream
// (resource is deployments, daemonsets or jobs) and calls fn for every entry
// until the stream ends or fn returns an error. tail limits the history of
// each instance, -1 means everything. With follow the stream goes on, and
// instances that appear later join it, until ctx is cancelled or the workload
// cannot produce output any more.
func (c *Client) WorkloadLogs(ctx context.Context, resource, name string, follow bool, tail int, fn func(api.LogEntry) error) error {
	q := url.Values{"format": {"json"}, "follow": {strconv.FormatBool(follow)}}
	if tail >= 0 {
		q.Set("tail", strconv.Itoa(tail))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+resourcePath(resource, name, "log")+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	c.authorize(req)
	resp, err := c.stream.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeError(resp)
	}
	dec := json.NewDecoder(resp.Body)
	for {
		var e api.LogEntry
		switch err := dec.Decode(&e); {
		case errors.Is(err, io.EOF):
			return nil
		case ctx.Err() != nil:
			return ctx.Err() // says more than "use of closed network connection"
		case err != nil:
			return err
		}
		if err := fn(e); err != nil {
			return err
		}
	}
}
