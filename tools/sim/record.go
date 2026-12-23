package main

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Haul is what the simulator itself did for one customer request. The
// auditor compares the platform against it.
type Haul struct {
	N             int
	JobID         string
	Accepted      bool        // a driver saw the job become theirs
	Pings         []time.Time // pinged_at of every ping the server accepted
	Priced        bool
	InvoiceAmount float64
	PayoutAmount  float64
	// What the platform answered to requests it has to treat specially.
	TicketRetaps          int  // a completed ticket was closed again
	TicketRetapAccepted   bool // and that was not refused
	RejectedCancelRefused bool // a rejected job could not be cancelled

	CustomerID   string
	OrderID      string
	BookingID    string
	Rejections   []string // reason codes given
	CancelReason string
	OldDrivers   []string // drivers the job was taken from
	OldMessages  []string // messages sent before it was taken away
	Messages     []string // messages that exist
	Incidents    []string
	Expenses     map[string]bool // expense id to the decision, true is approved
	Claimed      []string        // expense ids submitted
	Unclaimed    int             // an approval that was refused
	Expired      bool            // an offer ran out
	LateAccepted bool            // and could still be accepted
	Review       string
	Outcome      string // of the dispute
	HeldSeen     bool   // the invoice was held during the dispute
	HeldPaid     bool   // and could be paid while held
	DoublePaid   bool   // a second tap started another payment
}

// Finding is a known platform weakness seen during the run. It does not fail
// the run.
type Finding struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Count   int    `json:"count"`
	Example string `json:"example"`
}

// Recorder is the shared notebook of the run. Agents write to it; only the
// auditor and the report read what other agents wrote.
type Recorder struct {
	mu        sync.Mutex
	hauls     map[int]*Haul
	actions   map[string]map[string]int
	findings  map[string]*Finding
	decisions map[string]bool
	done      map[string]int
	run       RunRecord
}

// RunRecord is what the run did that belongs to no single haul.
type RunRecord struct {
	Orders      map[string]OrderRecord
	Schedules   []string
	Extras      map[string]string   // booking request id to declined or withdrawn
	Inspections map[string][]string // truck id to inspection ids
	Unsafe      map[string]bool     // trucks reported unsafe
	SeenDown    map[string]bool     // and seen out of service
	Adjustments map[string]string   // adjustment id to driver id
	Notes       []string            // what could not be exercised, and why
}

type OrderRecord struct {
	CustomerID string
	Cancelled  bool
}

func NewRecorder() *Recorder {
	return &Recorder{
		hauls:     map[int]*Haul{},
		actions:   map[string]map[string]int{},
		findings:  map[string]*Finding{},
		decisions: map[string]bool{},
		done:      map[string]int{},
		run: RunRecord{
			Orders: map[string]OrderRecord{}, Extras: map[string]string{}, Inspections: map[string][]string{},
			Unsafe: map[string]bool{}, SeenDown: map[string]bool{}, Adjustments: map[string]string{},
		},
	}
}

// Update changes the record of haul n.
func (r *Recorder) Update(n int, fn func(*Haul)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.hauls[n]
	if h == nil {
		h = &Haul{N: n}
		r.hauls[n] = h
	}
	fn(h)
}

// Hauls returns a copy, ordered by request number.
func (r *Recorder) Hauls() []Haul {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Haul, 0, len(r.hauls))
	for _, n := range slices.Sorted(maps.Keys(r.hauls)) {
		h := *r.hauls[n]
		h.Pings = slices.Clone(h.Pings)
		h.Rejections, h.OldDrivers = slices.Clone(h.Rejections), slices.Clone(h.OldDrivers)
		h.OldMessages, h.Messages = slices.Clone(h.OldMessages), slices.Clone(h.Messages)
		h.Incidents, h.Claimed = slices.Clone(h.Incidents), slices.Clone(h.Claimed)
		h.Expenses = maps.Clone(h.Expenses)
		out = append(out, h)
	}
	return out
}

func (r *Recorder) Action(agent, action string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.actions[agent] == nil {
		r.actions[agent] = map[string]int{}
	}
	r.actions[agent][action]++
}

func (r *Recorder) Actions() map[string]map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]map[string]int{}
	for k, v := range r.actions {
		out[k] = maps.Clone(v)
	}
	return out
}

func (r *Recorder) Finding(id, text, example string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.findings[id]
	if f == nil {
		f = &Finding{ID: id, Text: text, Example: example}
		r.findings[id] = f
	}
	f.Count++
}

func (r *Recorder) Findings() []Finding {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Finding{}
	for _, id := range slices.Sorted(maps.Keys(r.findings)) {
		out = append(out, *r.findings[id])
	}
	return out
}

// Decision notes a policy decision so that two runs can be compared.
func (r *Recorder) Decision(n int, format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.decisions[fmt.Sprintf("job %d: ", n)+fmt.Sprintf(format, args...)] = true
}

// Decisions returns them ordered by job number, then text.
func (r *Recorder) Decisions() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	number := func(s string) int {
		head, _, _ := strings.Cut(strings.TrimPrefix(s, "job "), ":")
		n, _ := strconv.Atoi(head)
		return n
	}
	return slices.SortedFunc(maps.Keys(r.decisions), func(a, b string) int {
		if d := number(a) - number(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
}

// Did counts a behaviour that happened. The full day fails if one never did.
func (r *Recorder) Did(behaviour string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done[behaviour]++
}

func (r *Recorder) Done() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.done)
}

// Run changes the run record.
func (r *Recorder) Run(fn func(*RunRecord)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(&r.run)
}

// RunRecord returns a copy.
func (r *Recorder) RunRecord() RunRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.run
	c.Orders, c.Extras = maps.Clone(c.Orders), maps.Clone(c.Extras)
	c.Unsafe, c.SeenDown, c.Adjustments = maps.Clone(c.Unsafe), maps.Clone(c.SeenDown), maps.Clone(c.Adjustments)
	c.Inspections = map[string][]string{}
	for k, v := range r.run.Inspections {
		c.Inspections[k] = slices.Clone(v)
	}
	c.Schedules, c.Notes = slices.Clone(c.Schedules), slices.Clone(c.Notes)
	return c
}

// Note records, once, something the run could not exercise.
func (r *Recorder) Note(text string) {
	r.Run(func(rr *RunRecord) {
		if !slices.Contains(rr.Notes, text) {
			rr.Notes = append(rr.Notes, text)
		}
	})
}

// addOnce appends v unless it is already there.
func addOnce(list []string, v string) []string {
	if v == "" || slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}
