package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The same vector is published in the README for receivers.
func TestSignatureVector(t *testing.T) {
	got := Sign("whsec_test_vector_not_secret", 1700000000, []byte(`{"event_id":"evt_test","type":"transfer.settled"}`))
	want := "t=1700000000,v1=93e00efb1b0e84f89e9ef7bac18e8f84241ff9297aa4e1db6063fc701cc68998"
	if got != want {
		t.Fatalf("got %s", got)
	}
}

type receiver struct {
	mu     sync.Mutex
	srv    *httptest.Server
	status int
	events []Event
	t      *testing.T
	clock  *fakeClock
}

func newReceiver(t *testing.T) *receiver {
	r := &receiver{status: http.StatusNoContent, t: t}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		body, _ := io.ReadAll(req.Body)
		header := req.Header.Get(SignatureHeader)
		ts, _, _ := strings.Cut(strings.TrimPrefix(header, "t="), ",")
		sec, _ := strconv.ParseInt(ts, 10, 64)
		if Sign("s", sec, body) != header || (r.clock != nil && sec != r.clock.Now().Unix()) {
			t.Errorf("bad signature %q", header)
		}
		var ev Event
		if err := json.Unmarshal(body, &ev); err != nil {
			t.Error(err)
		}
		r.events = append(r.events, ev)
		w.WriteHeader(r.status)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func webhookFixture(t *testing.T, change func(*Options)) (*fixture, *receiver) {
	r := newReceiver(t)
	opt := options()
	opt.Webhooks.URLs = []string{r.srv.URL}
	if change != nil {
		change(&opt)
	}
	f := newFixture(t, opt)
	r.clock = f.clock
	return f, r
}

func (f *fixture) deliver() { f.DeliverDue(context.Background(), webhookClient()) }

func TestWebhookRetryIsBounded(t *testing.T) {
	f, r := webhookFixture(t, nil)
	r.status = http.StatusInternalServerError
	tr := f.send("a", f.customer, f.company, 1)
	f.pass(2 * time.Second)

	f.deliver()
	f.deliver() // not due yet
	if len(r.events) != 1 {
		t.Fatalf("%d attempts", len(r.events))
	}
	f.clock.Add(time.Second)
	f.deliver()
	f.clock.Add(time.Second)
	f.deliver() // the second delay is 2s
	if len(r.events) != 2 {
		t.Fatalf("%d attempts", len(r.events))
	}
	f.clock.Add(time.Second)
	f.deliver()
	if len(r.events) != 3 || f.Pending() != 0 {
		t.Fatalf("%d attempts, %d pending", len(r.events), f.Pending())
	}
	for _, ev := range r.events {
		if ev.ID != r.events[0].ID || ev.Type != "transfer.settled" || ev.Transfer.ID != tr.ID || ev.Notice != Notice {
			t.Fatalf("unexpected event %+v", ev)
		}
	}
}

func TestWebhookTypesAndSuccess(t *testing.T) {
	f, r := webhookFixture(t, nil)
	f.send("broke", f.driver, f.company, 1)
	tr := f.send("ok", f.customer, f.company, 1)
	f.pass(2 * time.Second)
	if _, err := f.Return(tr.ID); err != nil {
		t.Fatal(err)
	}
	f.deliver()
	var types []string
	for _, ev := range r.events {
		types = append(types, ev.Type)
	}
	if strings.Join(types, " ") != "transfer.failed transfer.settled transfer.returned" || f.Pending() != 0 {
		t.Fatalf("%v, %d pending", types, f.Pending())
	}
}

func TestWebhookDoesNotFollowRedirects(t *testing.T) {
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer other.Close()
	redirect := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer redirect.Close()
	opt := options()
	opt.Webhooks.URLs = []string{redirect.URL}
	f := newFixture(t, opt)
	f.send("broke", f.driver, f.company, 1)
	f.deliver()
	if hit || f.Pending() != 1 {
		t.Fatalf("hit %v pending %d", hit, f.Pending())
	}
}

func TestWebhookDuplicates(t *testing.T) {
	f, r := webhookFixture(t, func(o *Options) { o.Webhooks.DuplicateRate = 1 })
	f.send("broke", f.driver, f.company, 1)
	f.deliver()
	if len(r.events) != 2 || r.events[0].ID != r.events[1].ID {
		t.Fatalf("%+v", r.events)
	}
}

func TestWebhookReorder(t *testing.T) {
	f, r := webhookFixture(t, func(o *Options) { o.Webhooks.ReorderRate = 1 })
	first := f.send("first", f.driver, f.company, 1)
	f.opt.Webhooks.ReorderRate = 0
	second := f.send("second", f.driver, f.company, 1)
	f.deliver()
	f.clock.Add(3 * time.Second)
	f.deliver()
	if len(r.events) != 2 || r.events[0].Transfer.ID != second.ID || r.events[1].Transfer.ID != first.ID {
		t.Fatalf("not reordered: %+v", r.events)
	}
}
