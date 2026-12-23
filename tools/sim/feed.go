// The live page (-feed): what the agents do, as they do it. Read-only and on
// this machine only. It shows the same lines as the log, so no token or
// password ever reaches it.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Event is one line of the feed.
type Event struct {
	At     time.Time `json:"at"`
	Agent  string    `json:"agent"`
	Action string    `json:"action"`
	Job    string    `json:"job"`
	Detail string    `json:"detail"`
}

const feedHistory = 500

// Feed keeps the last events and hands new ones to whoever is watching. A nil
// Feed ignores everything.
type Feed struct {
	mu     sync.Mutex
	recent []Event
	subs   map[chan Event]bool
}

func NewFeed() *Feed { return &Feed{subs: map[chan Event]bool{}} }

// publish never blocks: a watcher that cannot keep up misses lines.
func (f *Feed) publish(e Event) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recent = append(f.recent, e)
	if len(f.recent) > feedHistory {
		f.recent = f.recent[len(f.recent)-feedHistory:]
	}
	for ch := range f.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

func (f *Feed) watch() ([]Event, chan Event, func()) {
	ch := make(chan Event, 256)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs[ch] = true
	return slices.Clone(f.recent), ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.subs, ch)
	}
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func checkFeedAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || !isLoopback(host) {
		return errors.New("-feed must be a loopback address with a port, such as 127.0.0.1:18100")
	}
	return nil
}

const feedPage = `<!doctype html><meta charset="utf-8"><title>Truck Work simulator</title>
<style>body{font:13px monospace;margin:1rem;background:#0b1f33;color:#e6f4f1}td{padding:0 .8rem 0 0;white-space:nowrap}</style>
<h1>Truck Work simulator, live</h1><p>Demo data. Payments are SIMULATED.</p><table><tbody id="rows"></tbody></table>
<script>
const rows = document.getElementById('rows');
const source = new EventSource('/events');
source.onopen = () => rows.replaceChildren();
source.onmessage = (m) => {
  const e = JSON.parse(m.data);
  const tr = document.createElement('tr');
  for (const v of [new Date(e.at).toLocaleTimeString(), e.agent, e.action, e.job, e.detail]) {
    const td = document.createElement('td');
    td.textContent = v;
    tr.appendChild(td);
  }
  rows.prepend(tr);
  while (rows.children.length > 500) rows.lastChild.remove();
};
</script>`

func (f *Feed) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(feedPage))
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		flush, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		send := func(e Event) bool {
			b, err := json.Marshal(e)
			if err == nil {
				_, err = fmt.Fprintf(w, "data: %s\n\n", b)
			}
			flush.Flush()
			return err == nil
		}
		recent, ch, stop := f.watch()
		defer stop()
		flush.Flush()
		for _, e := range recent {
			if !send(e) {
				return
			}
		}
		for {
			select {
			case <-r.Context().Done():
				return
			case e := <-ch:
				if !send(e) {
					return
				}
			}
		}
	})
	// A page elsewhere that resolves its own name to this machine is refused.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if !isLoopback(host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Sim) serveFeed(addr string) (func(), error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("-feed: %w", err)
	}
	s.feed = NewFeed()
	srv := &http.Server{Handler: s.feed.handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(l) }()
	s.log("sim", "feed", "", "http://"+l.Addr().String()+"/")
	return func() { _ = srv.Close() }, nil
}
