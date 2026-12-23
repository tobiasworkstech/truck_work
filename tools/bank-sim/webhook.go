package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// SignatureHeader carries "t=<unix>,v1=<hex hmac-sha256(secret, t.body)>".
const SignatureHeader = "X-Bank-Signature"

// WebhookOptions come from startup configuration only, never from a request.
type WebhookOptions struct {
	URLs          []string
	Secret        string
	MaxAttempts   int
	Backoff       time.Duration // first retry delay, doubled each time
	MaxBackoff    time.Duration
	DuplicateRate float64
	ReorderRate   float64
	ReorderDelay  time.Duration
}

// Event is the webhook body.
type Event struct {
	Notice    string    `json:"notice"`
	ID        string    `json:"event_id"`
	Type      string    `json:"type"`
	Transfer  Transfer  `json:"transfer"`
	CreatedAt time.Time `json:"created_at"`
}

// Delivery is one event waiting to reach one URL.
type Delivery struct {
	ID       string    `json:"id"`
	EventID  string    `json:"event_id"`
	URL      string    `json:"url"`
	Body     []byte    `json:"body"`
	Attempts int       `json:"attempts"`
	NextAt   time.Time `json:"next_at"` // wall clock, unaffected by clock advance
}

// Sign returns the signature header value for a body sent at unix time t.
func Sign(secret string, t int64, body []byte) string {
	ts := strconv.FormatInt(t, 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

// emit queues the event for a transfer's new state. The caller holds b.mu.
func (b *Bank) emit(t *transferRec) {
	opt := b.opt.Webhooks
	if len(opt.URLs) == 0 {
		return
	}
	ev := Event{Notice: Notice, ID: newID("evt"), Type: "transfer." + t.State, Transfer: t.Transfer, CreatedAt: b.now()}
	body, err := json.Marshal(ev)
	if err != nil {
		slog.Error("encode event", "error", err)
		return
	}
	for _, url := range opt.URLs {
		at := b.clock.Now()
		if b.rng.Float64() < opt.ReorderRate {
			at = at.Add(opt.ReorderDelay) // later events overtake this one
		}
		copies := 1
		if b.rng.Float64() < opt.DuplicateRate {
			copies = 2
		}
		for range copies {
			b.deliveries = append(b.deliveries, &Delivery{ID: newID("dlv"), EventID: ev.ID, URL: url, Body: body, NextAt: at})
		}
	}
}

func (b *Bank) dueDeliveries() []Delivery {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ready() != nil {
		return nil
	}
	now := b.clock.Now()
	var due []Delivery
	for _, d := range b.deliveries {
		if !d.NextAt.After(now) {
			due = append(due, *d)
		}
	}
	slices.SortStableFunc(due, func(x, y Delivery) int { return x.NextAt.Compare(y.NextAt) })
	return due
}

func (b *Bank) finishDelivery(id string, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.deliveries, func(d *Delivery) bool { return d.ID == id })
	if i < 0 {
		return
	}
	d, opt := b.deliveries[i], b.opt.Webhooks
	d.Attempts++
	switch {
	case ok:
		b.deliveries = slices.Delete(b.deliveries, i, i+1)
	case d.Attempts >= opt.MaxAttempts:
		slog.Warn("giving up on a webhook", "event_id", d.EventID, "attempts", d.Attempts)
		b.deliveries = slices.Delete(b.deliveries, i, i+1)
	default:
		delay := opt.Backoff
		for n := 1; n < d.Attempts && delay < opt.MaxBackoff; n++ {
			delay *= 2
		}
		d.NextAt = b.clock.Now().Add(min(delay, opt.MaxBackoff))
	}
	_ = b.save() // logged in save; a lost mark only causes a redelivery
}

// Pending is the number of undelivered webhooks.
func (b *Bank) Pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.deliveries)
}

func webhookClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		// A redirect would send signed bodies somewhere not configured.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// DeliverDue sends every due webhook once. Delivery is at least once.
func (b *Bank) DeliverDue(ctx context.Context, client *http.Client) {
	for _, d := range b.dueDeliveries() {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(d.Body))
		ok := false
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(SignatureHeader, Sign(b.opt.Webhooks.Secret, b.clock.Now().Unix(), d.Body))
			var resp *http.Response
			if resp, err = client.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				resp.Body.Close()
				ok = resp.StatusCode >= 200 && resp.StatusCode < 300
			}
		}
		if ctx.Err() != nil {
			return
		}
		if !ok {
			slog.Debug("webhook delivery failed", "event_id", d.EventID, "attempt", d.Attempts+1)
		}
		b.finishDelivery(d.ID, ok)
	}
}
