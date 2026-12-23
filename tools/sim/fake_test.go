package main

// An in-memory gateway that behaves like the parts of the platform the
// simulator uses, including ownership rules and cursor paging.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeGateway struct {
	mu       sync.Mutex
	jobs     []*Job
	tickets  []*Ticket
	invoices []*Invoice
	payouts  []*Payout
	pings    []Position
	seq      int
	calls    map[string]int
	events   map[string][]TimelineEvent

	pageSize int
	authOff  bool
	tokens   map[string]caller

	payments     bool          // PAYMENTS=sim
	offerTTL     time.Duration // 0: offers do not expire
	noLogins     bool          // onboarding makes no Keycloak user
	mux          *http.ServeMux
	features     fakeFeatures
	bank         fakeBank
	keycloakSeen []string // passwords that were sent to the fake Keycloak

	// Faults.
	noInvoice    bool // completed jobs get no invoice
	doubleTicket bool // accepted jobs get two tickets
	leakToDriver bool // drivers may read any job
	repeatDone   bool // a repeated completion is recorded again
	absoluteURLs bool // photo links name the internal service
	miscount     bool // orders count one load too many as done
}

func (f *fakeGateway) move(j *Job, to string, why ...TimelineEvent) {
	if f.events == nil {
		f.events = map[string][]TimelineEvent{}
	}
	e := TimelineEvent{}
	if len(why) > 0 {
		e = why[0]
	}
	e.From, e.To = j.Status, to
	f.events[j.ID] = append(f.events[j.ID], e)
	j.Status = to
}

type caller struct{ sub, role string }

var fakeTokens = map[string]caller{
	tokenAdmin:          {"00000000-0000-0000-0000-000000000001", "staff"},
	tokenCustomer:       {customerID, "customer"},
	driverCast[0].Token: {driverCast[0].ID, "driver"},
	driverCast[1].Token: {driverCast[1].ID, "driver"},
	driverCast[2].Token: {driverCast[2].ID, "driver"},
}

func newFake(t *testing.T) (*fakeGateway, string) {
	t.Helper()
	f := &fakeGateway{pageSize: 3, calls: map[string]int{}, offerTTL: time.Second, tokens: map[string]caller{}}
	for token, c := range fakeTokens {
		f.tokens[token] = c
	}
	f.features.init()
	f.bank.init()
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	return f, srv.URL
}

func (f *fakeGateway) newID() string {
	f.seq++
	return fmt.Sprintf("%08d-0000-0000-0000-000000000000", f.seq)
}

func (f *fakeGateway) job(id string) *Job {
	for _, j := range f.jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

func (f *fakeGateway) ticket(id string) *Ticket {
	for _, t := range f.tickets {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func page[T any](w http.ResponseWriter, r *http.Request, size int, key string, items []T) {
	from, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
	to := min(from+size, len(items))
	body := map[string]any{key: items[min(from, len(items)):to]}
	if to < len(items) {
		body["next_cursor"] = strconv.Itoa(to)
	}
	reply(w, 200, body)
}

func reply(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

type handler = func(http.ResponseWriter, *http.Request, caller)

// route registers a handler with the roles that may call it.
func (f *fakeGateway) route(pattern, roles string, h handler) {
	f.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls[pattern]++
		f.tick()
		token := r.Header.Get("Authorization")
		c, ok := caller{}, false
		if len(token) > 7 {
			c, ok = f.tokens[token[7:]]
		}
		if f.authOff {
			c = caller{c.sub, "staff"}
		} else if !ok {
			w.WriteHeader(401)
			return
		} else if c.role != "staff" && !slices.Contains(strings.Fields(roles), c.role) {
			w.WriteHeader(403)
			return
		}
		h(w, r, c)
	})
}

// sees reports whether the caller may know of the job at all.
func (f *fakeGateway) sees(c caller, j *Job) bool {
	switch {
	case j == nil:
		return false
	case c.role == "driver":
		return j.driver() == c.sub || f.leakToDriver
	case c.role == "customer":
		return j.CustomerID == c.sub
	}
	return true
}

func (f *fakeGateway) handler() http.Handler {
	mux := http.NewServeMux()
	f.mux = mux
	route := f.route
	f.featureRoutes()
	f.bankRoutes()
	f.keycloakRoutes()

	route("GET /api/dispatch/drivers", "", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		var out []Person
		for _, d := range driverCast {
			out = append(out, Person{ID: d.ID, Name: d.Name})
		}
		reply(w, 200, out)
	})
	route("GET /api/dispatch/customers", "", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		reply(w, 200, append([]Person{{ID: customerID, Name: "Carol"}}, f.features.customers...))
	})
	route("GET /api/dispatch/jobs", "driver customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		var out []Job
		for _, j := range slices.Backward(f.jobs) {
			if s := r.URL.Query().Get("status"); s != "" && j.Status != s {
				continue
			}
			if c.role == "driver" && j.driver() != c.sub || c.role == "customer" && j.CustomerID != c.sub {
				continue
			}
			out = append(out, f.shown(c, j))
		}
		page(w, r, f.pageSize, "jobs", out)
	})
	route("POST /api/dispatch/jobs", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		j := &Job{}
		_ = json.NewDecoder(r.Body).Decode(j)
		j.ID = f.newID()
		f.move(j, stPending, TimelineEvent{ActorRole: "staff"})
		f.jobs = append(f.jobs, j)
		reply(w, 201, j)
	})
	route("GET /api/dispatch/jobs/{id}", "driver customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		j := f.job(r.PathValue("id"))
		if !f.sees(c, j) {
			w.WriteHeader(404)
			return
		}
		reply(w, 200, f.shown(c, j))
	})
	route("POST /api/dispatch/jobs/{id}/assign", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		var in struct {
			DriverID string `json:"driver_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		j := f.job(r.PathValue("id"))
		if !slices.Contains([]string{stPending, stOffered, stRejected}, j.Status) {
			w.WriteHeader(409)
			return
		}
		f.offer(j, in.DriverID, "")
		reply(w, 200, j)
	})
	decide := func(to string) func(http.ResponseWriter, *http.Request, caller) {
		return func(w http.ResponseWriter, r *http.Request, c caller) {
			j := f.job(r.PathValue("id"))
			switch {
			case c.role == "driver" && j.driver() != c.sub:
				w.WriteHeader(403)
			case j.Status != stOffered:
				w.WriteHeader(409)
			default:
				var in struct{ Reason, Note string }
				_ = json.NewDecoder(r.Body).Decode(&in)
				f.move(j, to, TimelineEvent{ActorRole: c.role, DriverID: c.sub, Reason: in.Reason, Note: in.Note})
				j.OfferExpiresAt = nil
				if to == stAccepted {
					if t := f.ticketFor(j.ID); t != nil {
						t.DriverID = j.driver()
					} else {
						f.addTicket(j)
					}
					if f.doubleTicket {
						f.addTicket(j)
					}
				}
				reply(w, 200, j)
			}
		}
	}
	route("POST /api/dispatch/jobs/{id}/accept", "driver", decide(stAccepted))
	route("POST /api/dispatch/jobs/{id}/reject", "driver", decide(stRejected))
	route("POST /api/dispatch/jobs/{id}/status", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		var in struct{ Status, Reason, Note string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		j := f.job(r.PathValue("id"))
		if c.role == "driver" && j.driver() != c.sub {
			w.WriteHeader(403)
			return
		}
		next := map[string][]string{
			stPending: {stCancelled}, stOffered: {stCancelled}, stAccepted: {stEnRoute, stCancelled},
			stEnRoute: {stOnSite, stCancelled}, stOnSite: {stEnRouteDropoff, stCompleted, stCancelled},
			stEnRouteDropoff: {stCompleted, stCancelled}, stRejected: {stCancelled},
		}
		if in.Status != j.Status && !slices.Contains(next[j.Status], in.Status) {
			w.WriteHeader(409)
			return
		}
		if in.Status != j.Status || f.repeatDone {
			why := TimelineEvent{ActorRole: c.role}
			if in.Status == stCancelled {
				why.Reason, why.Note = in.Reason, in.Note
			}
			f.move(j, in.Status, why)
			if in.Status == stCancelled {
				f.cancelled(j)
			}
		}
		if j.Status == stCompleted {
			f.draftMoney(j)
		}
		reply(w, 200, j)
	})

	route("GET /api/dispatch/jobs/{id}/timeline", "driver customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		if !f.sees(c, f.job(r.PathValue("id"))) {
			w.WriteHeader(404)
			return
		}
		events := slices.Clone(f.events[r.PathValue("id")])
		if c.role == "customer" {
			for i := range events {
				events[i].DriverID, events[i].Note = "", ""
			}
		}
		reply(w, 200, map[string]any{"events": events})
	})
	route("GET /api/tickets/tickets/{id}/photos/{n}", "driver customer", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		_, _ = w.Write([]byte("jpeg"))
	})

	route("GET /api/tickets/tickets", "driver customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		var out []Ticket
		for _, t := range slices.Backward(f.tickets) {
			if c.role == "driver" && t.DriverID != c.sub || c.role == "customer" && f.job(t.JobID).CustomerID != c.sub {
				continue
			}
			if s := r.URL.Query().Get("job_id"); s != "" && t.JobID != s {
				continue
			}
			if s := r.URL.Query().Get("review_status"); s != "" && t.ReviewStatus != s {
				continue
			}
			out = append(out, *t)
		}
		page(w, r, f.pageSize, "tickets", out)
	})
	route("GET /api/tickets/tickets/{id}", "driver customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		t := f.ticket(r.PathValue("id"))
		if t == nil || c.role == "driver" && t.DriverID != c.sub || c.role == "customer" && f.job(t.JobID).CustomerID != c.sub {
			w.WriteHeader(404)
			return
		}
		base := "/api/tickets/tickets/"
		if f.absoluteURLs {
			base = "http://ticket-svc:8082/tickets/"
		}
		urls := []string{}
		for i := range t.PhotoKeys {
			urls = append(urls, base+t.ID+"/photos/"+strconv.Itoa(i))
		}
		reply(w, 200, map[string]any{"ticket": t, "photo_urls": urls})
	})
	route("POST /api/tickets/tickets/{id}/photo", "driver", func(w http.ResponseWriter, r *http.Request, _ caller) {
		file, _, err := r.FormFile("photo")
		if err != nil {
			w.WriteHeader(400)
			return
		}
		file.Close()
		t := f.ticket(r.PathValue("id"))
		if key := r.Header.Get("Idempotency-Key"); key == "" || !f.features.keys[key] {
			f.features.keys[key] = true
			t.PhotoKeys = append(t.PhotoKeys, f.newID())
		}
		reply(w, 200, map[string]any{"ticket": t})
	})
	route("PATCH /api/tickets/tickets/{id}", "driver", func(w http.ResponseWriter, r *http.Request, _ caller) {
		t := f.ticket(r.PathValue("id"))
		var in struct{ Notes string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		t.Notes = in.Notes
		reply(w, 200, t)
	})
	route("POST /api/tickets/tickets/{id}/complete", "driver", func(w http.ResponseWriter, r *http.Request, _ caller) {
		t := f.ticket(r.PathValue("id"))
		if len(t.PhotoKeys) < 2 {
			w.WriteHeader(400)
			return
		}
		if t.Status == "completed" {
			w.WriteHeader(409)
			return
		}
		now := time.Now()
		t.Status, t.CompletedAt = "completed", &now
		reply(w, 200, t)
	})

	route("POST /api/tracking/tracking/ping", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		var p Ping
		_ = json.NewDecoder(r.Body).Decode(&p)
		if j := f.job(p.JobID); j == nil || c.role == "driver" && j.driver() != c.sub {
			w.WriteHeader(404)
			return
		}
		f.pings = append(f.pings, Position{p.JobID, c.sub, p.Latitude, p.Longitude, p.PingedAt})
		w.WriteHeader(201)
	})
	route("GET /api/tracking/tracking/history/{id}", "driver customer", func(w http.ResponseWriter, r *http.Request, _ caller) {
		var out []Position
		for _, p := range f.pings {
			if p.JobID == r.PathValue("id") {
				out = append(out, p)
			}
		}
		reply(w, 200, out)
	})
	route("GET /api/tracking/tracking/live", "", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		reply(w, 200, f.pings)
	})

	f.moneyRoutes()
	return mux
}

// addTicket makes the job's ticket. After a reassignment the new driver gets
// the one there is.
func (f *fakeGateway) addTicket(j *Job) {
	f.tickets = append(f.tickets, &Ticket{
		ID: f.newID(), JobID: j.ID, DriverID: j.driver(), Status: "pending", ReviewStatus: "none", CreatedAt: time.Now(),
	})
}
