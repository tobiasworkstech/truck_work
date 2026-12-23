package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Request is one API call.
type Request struct {
	Token  string // empty sends no Authorization header
	Method string
	Path   string // below <gateway>/api/, e.g. "dispatch/jobs/<id>"
	Route  string // statistics label, e.g. "GET dispatch/jobs/{id}"
	Body   any    // sent as JSON
	Raw    []byte // sent as is, with Type
	Type   string
	// Expect lists the statuses that are a normal answer. Default: 200, 201.
	Expect []int
	// Idempotent marks a request that may be sent again after a 5xx or a
	// network error, when it is unknown whether it was applied.
	Idempotent bool
	Key        string // Idempotency-Key header
	Out        any    // decoded from a 2xx JSON body
}

// StatusError is an answer whose status was not expected.
type StatusError struct {
	Route  string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s: status %d: %s", e.Route, e.Status, e.Body)
}

type routeStats struct {
	calls, errors, retries int
	latencies              []time.Duration
}

// RouteReport is the per-route line of the summary.
type RouteReport struct {
	Route   string  `json:"route"`
	Calls   int     `json:"calls"`
	Errors  int     `json:"errors"`
	Retries int     `json:"retries"`
	P95ms   float64 `json:"p95_ms"`
}

// Client calls the gateway and keeps per-route statistics.
type Client struct {
	base    string
	http    *http.Client
	backoff time.Duration
	onRetry func(route string, attempt int, cause string)

	// attempts is how often a retryable request is sent.
	attempts int
	// sessions are the signed-in users; a Request.Token naming one is
	// replaced by its current access token. Set before the run starts.
	sessions map[string]func(context.Context) (string, error)

	mu    sync.Mutex
	stats map[string]*routeStats
}

const maxAttempts = 5

func NewClient(gateway string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // the loopback guard must not be bypassed by a proxy
	transport.MaxIdleConnsPerHost = 16
	return &Client{
		base: strings.TrimRight(gateway, "/"),
		http: &http.Client{
			Timeout:   15 * time.Second,
			Transport: transport,
			// A redirect could lead off this machine; never follow one.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		backoff:  200 * time.Millisecond,
		attempts: maxAttempts,
		sessions: map[string]func(context.Context) (string, error){},
		stats:    map[string]*routeStats{},
	}
}

// Do sends the request and returns the final status. A 429 is always retried
// (the gateway rejected it before any service saw it); 5xx and network errors
// only when the request is idempotent.
func (c *Client) Do(ctx context.Context, r Request) (int, error) {
	body := r.Raw
	contentType := r.Type
	if r.Body != nil {
		b, err := json.Marshal(r.Body)
		if err != nil {
			return 0, fmt.Errorf("%s: encode: %w", r.Route, err)
		}
		body, contentType = b, "application/json"
	}
	expect := r.Expect
	if len(expect) == 0 {
		expect = []int{http.StatusOK, http.StatusCreated}
	}

	for attempt := 1; ; attempt++ {
		status, data, retryAfter, took, err := c.once(ctx, r, body, contentType)
		if ctx.Err() != nil {
			return status, ctx.Err()
		}
		retryable := status == http.StatusTooManyRequests ||
			(r.Idempotent && (err != nil || status >= 500))
		if retryable && attempt < c.attempts && !slices.Contains(expect, status) {
			c.record(r.Route, took, false, true)
			if c.onRetry != nil {
				cause := strconv.Itoa(status)
				if err != nil {
					cause = err.Error()
				}
				c.onRetry(r.Route, attempt, cause)
			}
			wait := max(min(c.backoff<<(attempt-1), 2*time.Second), min(retryAfter, 5*time.Second))
			if !sleep(ctx, wait) {
				return status, ctx.Err()
			}
			continue
		}
		ok := err == nil && slices.Contains(expect, status)
		c.record(r.Route, took, !ok, false)
		if err != nil {
			return status, fmt.Errorf("%s: %w", r.Route, err)
		}
		if !ok {
			return status, &StatusError{Route: r.Route, Status: status, Body: snippet(data)}
		}
		if raw, isRaw := r.Out.(*[]byte); isRaw && status >= 200 && status < 300 {
			*raw = data
		} else if r.Out != nil && status >= 200 && status < 300 {
			if err := json.Unmarshal(data, r.Out); err != nil {
				return status, fmt.Errorf("%s: decode: %w", r.Route, err)
			}
		}
		return status, nil
	}
}

func (c *Client) once(ctx context.Context, r Request, body []byte, contentType string) (status int, data []byte, retryAfter, took time.Duration, err error) {
	req, err := http.NewRequestWithContext(ctx, r.Method, c.base+"/api/"+r.Path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, 0, 0, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	token := r.Token
	if session := c.sessions[token]; session != nil {
		if token, err = session(ctx); err != nil {
			return 0, nil, 0, 0, err
		}
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if r.Key != "" {
		req.Header.Set("Idempotency-Key", r.Key)
	}
	start := time.Now()
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, 0, time.Since(start), err
	}
	defer res.Body.Close()
	data, err = io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if secs, convErr := strconv.Atoi(res.Header.Get("Retry-After")); convErr == nil {
		retryAfter = time.Duration(secs) * time.Second
	}
	return res.StatusCode, data, retryAfter, time.Since(start), err
}

func (c *Client) record(route string, took time.Duration, failed, retried bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stats[route]
	if s == nil {
		s = &routeStats{}
		c.stats[route] = s
	}
	s.calls++
	s.latencies = append(s.latencies, took)
	if failed {
		s.errors++
	}
	if retried {
		s.retries++
	}
}

// Routes returns the statistics sorted by route.
func (c *Client) Routes() []RouteReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]RouteReport, 0, len(c.stats))
	for route, s := range c.stats {
		out = append(out, RouteReport{
			Route: route, Calls: s.calls, Errors: s.errors, Retries: s.retries,
			P95ms: float64(percentile(s.latencies, 95).Microseconds()) / 1000,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Route < out[j].Route })
	return out
}

// percentile uses the nearest-rank method.
func percentile(d []time.Duration, p int) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := slices.Clone(d)
	slices.Sort(s)
	rank := (p*len(s) + 99) / 100
	return s[max(rank-1, 0)]
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

func hasStatus(err error, statuses ...int) bool {
	var se *StatusError
	return errors.As(err, &se) && slices.Contains(statuses, se.Status)
}

// sleep waits for d and reports false if ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
