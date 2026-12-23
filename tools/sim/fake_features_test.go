// The newer parts of the fake platform: bookings, orders, trucks, messages,
// problems, expenses, payments, statements, a SIMULATED bank and a Keycloak.
package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type fakeMessage struct {
	Message
	job  string
	seq  int
	read bool
}

type fakeBooking struct {
	Booking
	Dropoff    string  `json:"dropoff"`
	DropoffLat float64 `json:"dropoff_lat"`
	DropoffLng float64 `json:"dropoff_lng"`
}

type fakeExpense struct {
	Expense
	key, note string
}

type fakeFeatures struct {
	keys        map[string]bool // Idempotency-Keys used
	customers   []Person
	duty        map[string]bool // drivers off duty
	since       map[string]int  // job id to when its driver got it
	bookings    []*fakeBooking
	orders      []*Order
	schedules   []*Schedule
	trucks      []*Truck
	inspections map[string][]Inspection
	messages    []*fakeMessage
	incidents   []*Incident
	incidentKey map[string]string
	expenses    []*fakeExpense
	adjustments []fakeAdjustment
	attempts    map[string][]*Attempt // by record id
	logins      map[string]*fakeLogin // by username
	codes       map[string]*fakeLogin
}

type fakeAdjustment struct {
	ID          string `json:"id"`
	AmountCents int64  `json:"amount_cents"`
	driver      string
}

func (ff *fakeFeatures) init() {
	ff.keys, ff.duty, ff.since = map[string]bool{}, map[string]bool{}, map[string]int{}
	ff.inspections, ff.incidentKey = map[string][]Inspection{}, map[string]string{}
	ff.attempts, ff.logins, ff.codes = map[string][]*Attempt{}, map[string]*fakeLogin{}, map[string]*fakeLogin{}
}

func body[T any](r *http.Request) T {
	var v T
	_ = json.NewDecoder(r.Body).Decode(&v)
	return v
}

func find[T any](list []*T, ok func(*T) bool) *T {
	if i := slices.IndexFunc(list, ok); i >= 0 {
		return list[i]
	}
	return nil
}

func (f *fakeGateway) ticketFor(jobID string) *Ticket {
	return find(f.tickets, func(t *Ticket) bool { return t.JobID == jobID })
}

// tick does what time does: offers run out and transfers settle.
func (f *fakeGateway) tick() {
	for _, j := range f.jobs {
		if j.Status == stOffered && j.OfferExpiresAt != nil && time.Now().After(*j.OfferExpiresAt) {
			f.move(j, stPending, TimelineEvent{ActorRole: "system", DriverID: j.driver(), Reason: "offer_expired"})
			j.DriverID, j.OfferedAt, j.OfferExpiresAt = nil, nil, nil
		}
	}
	f.settleDue()
}

func (f *fakeGateway) offer(j *Job, driver, reason string) {
	now := time.Now()
	if j.driver() != driver {
		f.seq++
		f.features.since[j.ID] = f.seq
	}
	j.DriverID, j.OfferedAt, j.OfferExpiresAt = &driver, &now, nil
	if f.offerTTL > 0 {
		until := now.Add(f.offerTTL)
		j.OfferExpiresAt = &until
	}
	f.move(j, stOffered, TimelineEvent{ActorRole: "staff", DriverID: driver, Reason: reason})
}

// shown is a job as the caller gets it.
func (f *fakeGateway) shown(c caller, j *Job) Job {
	out := *j
	if c.role == "customer" {
		out.OpenIncidents, out.UnreadMessages = nil, nil
		return out
	}
	open, unread := 0, 0
	for _, i := range f.features.incidents {
		if i.JobID == j.ID && i.Status == "open" {
			open++
		}
	}
	for _, m := range f.features.messages {
		if m.job == j.ID && !m.read && (m.Sender == "driver") == (c.role == "staff") && (c.role == "staff" || m.seq > f.features.since[j.ID]) {
			unread++
		}
	}
	out.OpenIncidents, out.UnreadMessages = &open, &unread
	return out
}

// cancelled moves the expenses already approved for a job to their own payout.
func (f *fakeGateway) cancelled(j *Job) {
	for _, e := range f.features.expenses {
		if e.JobID == j.ID && e.Status == "approved" && e.PayoutID == nil {
			f.link(e, f.expensePayout(j.ID, e.DriverID))
		}
	}
}

func (f *fakeGateway) payoutFor(jobID, driver, kind string) *Payout {
	return find(f.payouts, func(p *Payout) bool {
		return *p.JobID == jobID && p.DriverID == driver && p.Kind == kind && (kind == "job" || p.Status == "pending")
	})
}

func (f *fakeGateway) expensePayout(jobID, driver string) *Payout {
	if p := f.payoutFor(jobID, driver, "expenses"); p != nil {
		return p
	}
	p := &Payout{ID: f.newID(), JobID: &jobID, DriverID: driver, Kind: "expenses", Status: "pending", CreatedAt: time.Now()}
	f.payouts = append(f.payouts, p)
	return p
}

func (f *fakeGateway) link(e *fakeExpense, p *Payout) {
	e.PayoutID = &p.ID
	p.ExpensesCents += e.AmountCents
}

// draftMoney is idempotent per job, like the unique job_id constraints.
func (f *fakeGateway) draftMoney(j *Job) {
	if slices.ContainsFunc(f.payouts, func(p *Payout) bool { return *p.JobID == j.ID && p.Kind != "expenses" }) {
		return
	}
	id, cust := j.ID, j.CustomerID
	d := f.detention(j.ID)
	minutes := d.OnSiteMinutes
	if !f.noInvoice {
		f.invoices = append(f.invoices, &Invoice{ID: f.newID(), JobID: &id, CustomerID: &cust, Status: "draft",
			CreatedAt: time.Now(), DetentionMinutes: &minutes, DetentionSuggestedCents: &d.CustomerCents})
	}
	p := &Payout{ID: f.newID(), JobID: &id, DriverID: j.driver(), Kind: "job", Status: "draft", CreatedAt: time.Now(),
		DetentionMinutes: &minutes, DetentionSuggestedCents: &d.DriverCents}
	f.payouts = append(f.payouts, p)
	for _, e := range f.features.expenses {
		if e.JobID == id && e.DriverID == p.DriverID && e.Status == "approved" && e.PayoutID == nil {
			f.link(e, p)
		}
	}
}

// detention gives every visit a little more than the free time.
func (f *fakeGateway) detention(jobID string) Detention {
	n, _ := strconv.Atoi(jobID[:min(8, len(jobID))])
	d := Detention{FreeMinutes: 3}
	if slices.ContainsFunc(f.events[jobID], func(e TimelineEvent) bool { return e.To == stOnSite }) {
		d.OnSiteMinutes = 2 + n%5
		d.BillableMinutes = max(0, d.OnSiteMinutes-d.FreeMinutes)
		d.CustomerCents, d.DriverCents = int64(d.BillableMinutes)*100, int64(d.BillableMinutes)*50
	}
	return d
}

func (f *fakeGateway) newJob(customer string, b *fakeBooking) *Job {
	j := &Job{ID: f.newID(), CustomerID: customer, Pickup: b.Pickup, PickupLat: b.PickupLat, PickupLng: b.PickupLng,
		Dropoff: b.Dropoff, DropoffLat: b.DropoffLat, DropoffLng: b.DropoffLng, ScheduledAt: time.Now()}
	f.move(j, stPending, TimelineEvent{ActorRole: "staff"})
	f.jobs = append(f.jobs, j)
	return j
}

func (f *fakeGateway) order(id string) *Order {
	o := find(f.features.orders, func(o *Order) bool { return o.ID == id })
	if o == nil {
		return nil
	}
	out := *o
	out.Jobs = slices.Clone(o.Jobs)
	out.LoadsOrdered = len(out.Jobs)
	out.LoadsCompleted, out.LoadsActive, out.LoadsPending, out.LoadsCancelled = 0, 0, 0, 0
	for i := range out.Jobs {
		status := f.job(out.Jobs[i].ID).Status
		out.Jobs[i].Status = status
		switch status {
		case stCompleted:
			out.LoadsCompleted++
		case stCancelled:
			out.LoadsCancelled++
		case stPending, stRejected:
			out.LoadsPending++
		default:
			out.LoadsActive++
		}
	}
	if out.Status == "open" && out.LoadsActive+out.LoadsPending == 0 {
		out.Status = "cancelled"
		if out.LoadsCompleted > 0 {
			out.Status = "completed"
		}
	}
	if f.miscount {
		out.LoadsCompleted++
	}
	return &out
}

func (f *fakeGateway) featureRoutes() {
	route, ff := f.route, &f.features
	notFound := func(w http.ResponseWriter) { w.WriteHeader(404) }

	// Duty.
	driver := func(c caller, asked string) string {
		if c.role == "driver" {
			return c.sub
		}
		return asked
	}
	route("PUT /api/dispatch/drivers/{id}/duty", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		ff.duty[r.PathValue("id")] = !body[struct {
			On bool `json:"on_duty"`
		}](r).On
		reply(w, 200, map[string]any{})
	})
	route("PUT /api/dispatch/drivers/me/duty", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		in := body[struct {
			On bool   `json:"on_duty"`
			ID string `json:"driver_id"`
		}](r)
		ff.duty[driver(c, in.ID)] = !in.On
		reply(w, 200, map[string]any{})
	})
	route("GET /api/dispatch/drivers/me", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		id := driver(c, r.URL.Query().Get("driver_id"))
		on := !ff.duty[id]
		reply(w, 200, Person{ID: id, OnDuty: &on})
	})
	route("GET /api/dispatch/jobs/{id}/suggested-drivers", "", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		var items []map[string]any
		for _, on := range []bool{true, false} {
			for _, d := range driverCast {
				if !ff.duty[d.ID] == on {
					items = append(items, map[string]any{"driver_id": d.ID, "on_duty": on})
				}
			}
		}
		reply(w, 200, map[string]any{"items": items})
	})
	route("POST /api/dispatch/jobs/{id}/reassign", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		in := body[struct {
			DriverID string `json:"driver_id"`
		}](r)
		j := f.job(r.PathValue("id"))
		if j.driver() == in.DriverID || !slices.Contains([]string{stAccepted, stEnRoute, stOnSite, stEnRouteDropoff}, j.Status) {
			w.WriteHeader(409)
			return
		}
		old := j.driver()
		f.offer(j, in.DriverID, "reassigned")
		if t := f.ticketFor(j.ID); t != nil {
			t.DriverID = in.DriverID
		}
		for _, e := range ff.expenses {
			if e.JobID == j.ID && e.DriverID == old && e.Status == "approved" && e.PayoutID == nil {
				f.link(e, f.expensePayout(j.ID, old))
			}
		}
		reply(w, 200, j)
	})
	route("GET /api/dispatch/jobs/{id}/detention", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		if !f.sees(c, f.job(r.PathValue("id"))) {
			notFound(w)
			return
		}
		reply(w, 200, f.detention(r.PathValue("id")))
	})

	// Messages.
	talk := func(c caller, id string) *Job {
		if j := f.job(id); c.role != "customer" && f.sees(c, j) {
			return j
		}
		return nil
	}
	route("GET /api/dispatch/jobs/{id}/messages", "driver customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		j := talk(c, r.PathValue("id"))
		if j == nil {
			notFound(w)
			return
		}
		out := []Message{}
		for _, m := range ff.messages {
			if m.job == j.ID && (c.role == "staff" || m.seq > ff.since[j.ID]) {
				out = append(out, m.Message)
			}
		}
		reply(w, 200, map[string]any{"messages": out})
	})
	route("POST /api/dispatch/jobs/{id}/messages", "driver customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		j := talk(c, r.PathValue("id"))
		if j == nil {
			notFound(w)
			return
		}
		key := r.Header.Get("Idempotency-Key")
		if key != "" && ff.keys["m"+key] {
			m := find(ff.messages, func(m *fakeMessage) bool { return m.job == j.ID && m.Sender == "driver" })
			reply(w, 200, m.Message)
			return
		}
		ff.keys["m"+key] = true
		f.seq++
		m := &fakeMessage{Message: Message{ID: f.newID(), Sender: "dispatch", Text: body[Message](r).Text}, job: j.ID, seq: f.seq}
		if c.role == "driver" {
			m.Sender = "driver"
		}
		ff.messages = append(ff.messages, m)
		reply(w, 201, m.Message)
	})
	route("POST /api/dispatch/jobs/{id}/messages/read", "driver customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		if talk(c, r.PathValue("id")) == nil {
			notFound(w)
			return
		}
		for _, m := range ff.messages {
			if m.job == r.PathValue("id") && (m.Sender == "driver") == (c.role == "staff") {
				m.read = true
			}
		}
		reply(w, 200, map[string]any{})
	})

	// Problems.
	route("GET /api/dispatch/jobs/{id}/incidents", "driver customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		if talk(c, r.PathValue("id")) == nil {
			notFound(w)
			return
		}
		out := []Incident{}
		for _, i := range ff.incidents {
			if i.JobID == r.PathValue("id") {
				out = append(out, *i)
			}
		}
		reply(w, 200, map[string]any{"incidents": out})
	})
	route("POST /api/dispatch/jobs/{id}/incidents", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		j := talk(c, r.PathValue("id"))
		if j == nil {
			notFound(w)
			return
		}
		key := r.Header.Get("Idempotency-Key")
		if id := ff.incidentKey[key]; id != "" {
			reply(w, 200, find(ff.incidents, func(i *Incident) bool { return i.ID == id }))
			return
		}
		_, _, err := r.FormFile("photo")
		i := &Incident{ID: f.newID(), JobID: j.ID, Kind: r.FormValue("kind"), HasPhoto: err == nil, Status: "open"}
		ff.incidents, ff.incidentKey[key] = append(ff.incidents, i), i.ID
		reply(w, 201, i)
	})
	route("POST /api/dispatch/incidents/{id}/resolve", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		i := find(ff.incidents, func(i *Incident) bool { return i.ID == r.PathValue("id") })
		i.Status = "resolved"
		reply(w, 200, i)
	})
	route("GET /api/dispatch/incidents/{id}/photo", "", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		_, _ = w.Write([]byte("jpeg"))
	})

	// Booking requests.
	booking := func(id string) *fakeBooking {
		return find(ff.bookings, func(b *fakeBooking) bool { return b.ID == id })
	}
	route("POST /api/dispatch/booking-requests", "customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		b := body[fakeBooking](r)
		b.ID, b.Status = f.newID(), "pending"
		if c.role == "customer" {
			b.CustomerID = c.sub
		}
		ff.bookings = append(ff.bookings, &b)
		reply(w, 201, b)
	})
	route("GET /api/dispatch/booking-requests", "customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		var out []fakeBooking
		for _, b := range slices.Backward(ff.bookings) {
			if s := r.URL.Query().Get("status"); (s == "" || b.Status == s) && (c.role != "customer" || b.CustomerID == c.sub) {
				out = append(out, *b)
			}
		}
		page(w, r, f.pageSize, "booking_requests", out)
	})
	route("GET /api/dispatch/booking-requests/{id}", "customer", func(w http.ResponseWriter, r *http.Request, _ caller) {
		reply(w, 200, booking(r.PathValue("id")))
	})
	decide := func(to string) handler {
		return func(w http.ResponseWriter, r *http.Request, _ caller) {
			b := booking(r.PathValue("id"))
			if b.Status != "pending" {
				w.WriteHeader(409)
				return
			}
			b.Status = to
			if to != "approved" {
				reply(w, 200, b)
				return
			}
			j := f.newJob(b.CustomerID, b)
			b.JobID = &j.ID
			reply(w, 200, map[string]any{"job": j})
		}
	}
	route("POST /api/dispatch/booking-requests/{id}/approve", "", decide("approved"))
	route("POST /api/dispatch/booking-requests/{id}/decline", "", decide("declined"))
	route("POST /api/dispatch/booking-requests/{id}/withdraw", "customer", decide("withdrawn"))

	// Orders.
	route("POST /api/dispatch/orders", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		in := body[struct {
			fakeBooking
			Loads int `json:"loads_ordered"`
		}](r)
		o := &Order{ID: f.newID(), CustomerID: in.CustomerID, Status: "open"}
		for n := 1; n <= in.Loads; n++ {
			j := f.newJob(in.CustomerID, &in.fakeBooking)
			j.OrderID, j.LoadNumber = &o.ID, &n
			o.Jobs = append(o.Jobs, struct {
				ID         string `json:"id"`
				LoadNumber int    `json:"load_number"`
				Status     string `json:"status"`
			}{ID: j.ID, LoadNumber: n})
		}
		ff.orders = append(ff.orders, o)
		reply(w, 201, f.order(o.ID))
	})
	route("GET /api/dispatch/orders/{id}", "customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		o := f.order(r.PathValue("id"))
		if o == nil || c.role == "customer" && o.CustomerID != c.sub {
			notFound(w)
			return
		}
		reply(w, 200, o)
	})
	route("POST /api/dispatch/orders/{id}/cancel", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		now := f.order(r.PathValue("id"))
		if now.Status == "completed" {
			w.WriteHeader(409)
			return
		}
		reason := body[struct{ Reason string }](r).Reason
		find(ff.orders, func(o *Order) bool { return o.ID == now.ID }).Status = "cancelled"
		// Only loads that have not started are called off.
		for _, load := range now.Jobs {
			if j := f.job(load.ID); slices.Contains([]string{stPending, stOffered, stRejected, stAccepted}, j.Status) {
				f.move(j, stCancelled, TimelineEvent{ActorRole: "staff", Reason: reason})
				f.cancelled(j)
			}
		}
		reply(w, 200, f.order(now.ID))
	})
	route("POST /api/dispatch/order-schedules", "", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		sc := &Schedule{ID: f.newID(), Active: true}
		ff.schedules = append(ff.schedules, sc)
		reply(w, 201, sc)
	})
	route("POST /api/dispatch/order-schedules/{id}/pause", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		sc := find(ff.schedules, func(s *Schedule) bool { return s.ID == r.PathValue("id") })
		sc.Active = false
		reply(w, 200, sc)
	})
	route("GET /api/dispatch/order-schedules", "", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		reply(w, 200, map[string]any{"order_schedules": ff.schedules})
	})

	// Trucks.
	truck := func(id string) *Truck { return find(ff.trucks, func(t *Truck) bool { return t.ID == id }) }
	owns := func(c caller, t *Truck) bool {
		return t != nil && (c.role == "staff" || t.DriverID != nil && *t.DriverID == c.sub)
	}
	route("POST /api/trucks/trucks", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		t := body[Truck](r)
		t.ID = f.newID()
		ff.trucks = append(ff.trucks, &t)
		reply(w, 201, t)
	})
	route("GET /api/trucks/trucks/mine", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		out := []Truck{}
		for _, t := range ff.trucks {
			if t.DriverID != nil && *t.DriverID == driver(c, r.URL.Query().Get("driver_id")) {
				out = append(out, *t)
			}
		}
		reply(w, 200, map[string]any{"trucks": out})
	})
	route("GET /api/trucks/trucks/{id}", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		reply(w, 200, truck(r.PathValue("id")))
	})
	route("PUT /api/trucks/trucks/{id}/driver", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		t := truck(r.PathValue("id"))
		t.DriverID = body[Truck](r).DriverID
		reply(w, 200, t)
	})
	route("POST /api/trucks/trucks/{id}/status", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		t := truck(r.PathValue("id"))
		t.Status = body[Truck](r).Status
		reply(w, 200, t)
	})
	route("POST /api/trucks/trucks/{id}/inspections", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		t := truck(r.PathValue("id"))
		if !owns(c, t) {
			notFound(w)
			return
		}
		key := r.Header.Get("Idempotency-Key")
		if !ff.keys["i"+key] {
			ff.keys["i"+key] = true
			in := body[Inspection](r)
			in.ID = f.newID()
			ff.inspections[t.ID] = append(ff.inspections[t.ID], in)
			if in.Unsafe {
				t.Status = "maintenance"
			}
		}
		list := ff.inspections[t.ID]
		reply(w, 201, list[len(list)-1])
	})
	route("GET /api/trucks/trucks/{id}/inspections", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		t := truck(r.PathValue("id"))
		if !owns(c, t) {
			notFound(w)
			return
		}
		page(w, r, f.pageSize, "inspections", ff.inspections[t.ID])
	})

	// Ticket review.
	review := func(to string) handler {
		return func(w http.ResponseWriter, r *http.Request, _ caller) {
			t := f.ticket(r.PathValue("id"))
			switch {
			case t.ReviewStatus == to:
			case to == "resolved" && t.ReviewStatus == "disputed":
				t.ReviewStatus, t.ResolvedOutcome = to, body[struct{ Outcome string }](r).Outcome
			case to != "resolved" && t.ReviewStatus == "none" && t.Status == "completed":
				t.ReviewStatus = to
			default:
				w.WriteHeader(409)
				return
			}
			if i := f.invoiceFor(t.JobID); i != nil {
				i.OnHold = t.ReviewStatus == "disputed"
				i.Disputed = i.OnHold
			}
			reply(w, 200, t)
		}
	}
	route("POST /api/tickets/tickets/{id}/confirm", "customer", review("confirmed"))
	route("POST /api/tickets/tickets/{id}/dispute", "customer", review("disputed"))
	route("POST /api/tickets/tickets/{id}/resolve", "", review("resolved"))

	// Onboarding.
	route("POST /api/dispatch/customers/onboard", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		in := body[struct{ Name, Email string }](r)
		p := Person{ID: f.newID(), Name: in.Name}
		ff.customers = append(ff.customers, p)
		out := map[string]any{"customer": p, "invite": nil}
		if !f.noLogins {
			temp := "temp-" + randomString()
			ff.logins[in.Email] = &fakeLogin{sub: p.ID, password: temp}
			out["invite"] = map[string]string{"username": in.Email, "temp_password": temp}
		}
		reply(w, 201, out)
	})
}

func (f *fakeGateway) invoiceFor(jobID string) *Invoice {
	return find(f.invoices, func(i *Invoice) bool { return *i.JobID == jobID })
}

func (f *fakeGateway) shownInvoice(c caller, i *Invoice) Invoice {
	out := *i
	out.Payable = f.payments && i.Status == "pending" && i.Amount > 0 && !i.OnHold ||
		f.payments && i.Status == "payment_returned"
	out.Payment = f.latest(i.ID)
	if c.role == "customer" {
		out.DetentionMinutes, out.DetentionSuggestedCents, out.Disputed = nil, nil, false
	}
	return out
}

func (f *fakeGateway) shownPayout(c caller, p *Payout) Payout {
	out := *p
	out.TotalCents = toCents(p.Amount) + p.ExpensesCents
	out.Payable = f.payments && p.Status != "paid" && p.Status != "processing" && out.TotalCents > 0
	out.Payment = f.latest(p.ID)
	if c.role == "driver" {
		out.DetentionMinutes, out.DetentionSuggestedCents = nil, nil
	}
	return out
}

func (f *fakeGateway) latest(recordID string) *PaymentInfo {
	list := f.features.attempts[recordID]
	if len(list) == 0 {
		return nil
	}
	a := list[len(list)-1]
	return &PaymentInfo{State: a.State, Simulated: true, FailureCode: a.FailureCode}
}

// startPayment asks the SIMULATED bank for the money.
func (f *fakeGateway) startPayment(kind, id, from, to string, cents int64) {
	ref := fmt.Sprintf("%s:%s:%d", kind, id, len(f.features.attempts[id])+1)
	t := f.bank.transfer(from, to, cents, ref)
	f.features.attempts[id] = append(f.features.attempts[id],
		&Attempt{ID: f.newID(), State: "processing", AmountCents: cents, TransferID: t.ID})
}

func (f *fakeGateway) moneyRoutes() {
	route, ff := f.route, &f.features
	invoice := func(id string) *Invoice { return find(f.invoices, func(i *Invoice) bool { return i.ID == id }) }
	payout := func(id string) *Payout { return find(f.payouts, func(p *Payout) bool { return p.ID == id }) }
	payments := func(w http.ResponseWriter, r *http.Request, _ caller) {
		reply(w, 200, map[string]any{"payments": ff.attempts[r.PathValue("id")]})
	}

	route("GET /api/invoices/invoices", "customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		var out []Invoice
		for _, i := range slices.Backward(f.invoices) {
			if c.role == "customer" && (*i.CustomerID != c.sub || i.Status == "draft") {
				continue
			}
			out = append(out, f.shownInvoice(c, i))
		}
		page(w, r, f.pageSize, "items", out)
	})
	route("GET /api/invoices/invoices/{id}", "customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		reply(w, 200, f.shownInvoice(c, invoice(r.PathValue("id"))))
	})
	route("PUT /api/invoices/invoices/{id}", "", func(w http.ResponseWriter, r *http.Request, c caller) {
		i := invoice(r.PathValue("id"))
		if i.OnHold || i.Status == "processing" || i.Status == "paid" {
			w.WriteHeader(409)
			return
		}
		i.Amount, i.Status = body[struct{ Amount float64 }](r).Amount, "pending"
		reply(w, 200, f.shownInvoice(c, i))
	})
	route("GET /api/invoices/invoices/{id}/payments", "", payments)
	route("POST /api/invoices/invoices/{id}/pay", "customer", func(w http.ResponseWriter, r *http.Request, c caller) {
		i := invoice(r.PathValue("id"))
		expected := body[struct {
			Cents *int64 `json:"expected_amount_cents"`
		}](r).Cents
		switch {
		case !f.payments:
			w.WriteHeader(503)
		case i.Status == "processing" || i.Status == "paid":
			reply(w, 200, f.shownInvoice(c, i))
		case i.OnHold || expected != nil && *expected != toCents(i.Amount):
			w.WriteHeader(409)
		default:
			i.Status = "processing"
			f.startPayment("invoice", i.ID, f.bank.account(*i.CustomerID, 100_000_000).ID, f.bank.company, toCents(i.Amount))
			reply(w, 202, f.shownInvoice(c, i))
		}
	})

	route("GET /api/payouts/payouts", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		var out []Payout
		for _, p := range slices.Backward(f.payouts) {
			if c.role != "driver" || p.DriverID == c.sub {
				out = append(out, f.shownPayout(c, p))
			}
		}
		page(w, r, f.pageSize, "items", out)
	})
	route("GET /api/payouts/payouts/{id}", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		p := payout(r.PathValue("id"))
		if p == nil || c.role == "driver" && p.DriverID != c.sub {
			w.WriteHeader(404)
			return
		}
		reply(w, 200, f.shownPayout(c, p))
	})
	route("PUT /api/payouts/payouts/{id}", "", func(w http.ResponseWriter, r *http.Request, c caller) {
		p := payout(r.PathValue("id"))
		if p.Status == "paid" || p.Status == "processing" {
			w.WriteHeader(409)
			return
		}
		p.Amount, p.Status = body[struct{ Amount float64 }](r).Amount, "pending"
		reply(w, 200, f.shownPayout(c, p))
	})
	route("GET /api/payouts/payouts/{id}/payments", "", payments)
	route("POST /api/payouts/payouts/{id}/pay", "", func(w http.ResponseWriter, r *http.Request, c caller) {
		p := payout(r.PathValue("id"))
		expected := body[struct {
			Cents *int64 `json:"expected_amount_cents"`
		}](r).Cents
		total := toCents(p.Amount) + p.ExpensesCents
		switch {
		case !f.payments:
			p.Status = "paid"
			reply(w, 200, f.shownPayout(c, p))
		case p.Status == "processing" || p.Status == "paid":
			reply(w, 200, f.shownPayout(c, p))
		case p.Kind != "expenses" && f.job(*p.JobID).Status != stCompleted, expected != nil && *expected != total:
			w.WriteHeader(409)
		default:
			p.Status = "processing"
			f.startPayment("payout", p.ID, f.bank.company, f.bank.account(p.DriverID, 0).ID, total)
			reply(w, 202, f.shownPayout(c, p))
		}
	})
	route("POST /api/payouts/payouts/{id}/reopen", "", func(w http.ResponseWriter, r *http.Request, c caller) {
		p := payout(r.PathValue("id"))
		if p.Status != "payment_returned" {
			w.WriteHeader(409)
			return
		}
		p.Status = "pending"
		reply(w, 200, f.shownPayout(c, p))
	})

	// Expenses.
	expense := func(id string) *fakeExpense {
		return find(ff.expenses, func(e *fakeExpense) bool { return e.ID == id })
	}
	route("POST /api/payouts/expenses", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		me := c.sub
		if c.role != "driver" {
			me = r.FormValue("driver_id")
		}
		j := f.job(r.FormValue("job_id"))
		key := r.Header.Get("Idempotency-Key")
		if e := find(ff.expenses, func(e *fakeExpense) bool { return e.key == key && e.DriverID == me }); e != nil {
			reply(w, 200, e.Expense)
			return
		}
		if j == nil || j.driver() != me {
			w.WriteHeader(404)
			return
		}
		cents, _ := strconv.ParseInt(r.FormValue("amount_cents"), 10, 64)
		_, _, err := r.FormFile("receipt")
		e := &fakeExpense{Expense: Expense{ID: f.newID(), JobID: j.ID, DriverID: me, AmountCents: cents,
			HasReceipt: err == nil, Status: "submitted"}, key: key}
		ff.expenses = append(ff.expenses, e)
		reply(w, 201, e.Expense)
	})
	route("GET /api/payouts/expenses", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		var out []Expense
		for _, e := range slices.Backward(ff.expenses) {
			if s := r.URL.Query().Get("status"); (s == "" || e.Status == s) && (c.role != "driver" || e.DriverID == c.sub) {
				out = append(out, e.Expense)
			}
		}
		page(w, r, f.pageSize, "expenses", out)
	})
	route("GET /api/payouts/expenses/{id}/receipt", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		e := expense(r.PathValue("id"))
		if e == nil || !e.HasReceipt || c.role == "driver" && e.DriverID != c.sub {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte("jpeg"))
	})
	route("POST /api/payouts/expenses/{id}/approve", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		e := expense(r.PathValue("id"))
		j := f.job(e.JobID)
		own := f.payoutFor(e.JobID, e.DriverID, "job")
		switch {
		case e.Status == "approved":
		case e.Status != "submitted", own != nil && (own.Status == "paid" || own.Status == "processing"):
			w.WriteHeader(409)
			return
		default:
			e.Status = "approved"
			switch {
			case own != nil:
				f.link(e, own)
			case j.Status == stCancelled || j.driver() != e.DriverID:
				f.link(e, f.expensePayout(e.JobID, e.DriverID))
			}
		}
		reply(w, 200, e.Expense)
	})
	route("POST /api/payouts/expenses/{id}/reject", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		e := expense(r.PathValue("id"))
		if e.Status == "approved" {
			w.WriteHeader(409)
			return
		}
		e.Status = "rejected"
		reply(w, 200, e.Expense)
	})

	// Statements.
	statement := func(c caller, r *http.Request) map[string]any {
		me := c.sub
		if c.role != "driver" {
			me = r.URL.Query().Get("driver_id")
		}
		lines, adjustments := []map[string]any{}, []fakeAdjustment{}
		var amount, expenses, adjusted int64
		for _, p := range f.payouts {
			if p.DriverID == me && p.Status == "paid" {
				lines = append(lines, map[string]any{"payout_id": p.ID, "amount_cents": toCents(p.Amount), "expenses_cents": p.ExpensesCents})
				amount, expenses = amount+toCents(p.Amount), expenses+p.ExpensesCents
			}
		}
		for _, a := range ff.adjustments {
			if a.driver == me {
				adjustments = append(adjustments, a)
				adjusted += a.AmountCents
			}
		}
		return map[string]any{"lines": lines, "adjustments": adjustments, "totals": map[string]int64{
			"amount_cents": amount, "expenses_cents": expenses, "adjustments_cents": adjusted,
			"total_cents": amount + expenses + adjusted,
		}}
	}
	route("GET /api/payouts/settlements", "driver", func(w http.ResponseWriter, r *http.Request, c caller) {
		reply(w, 200, statement(c, r))
	})
	route("GET /api/payouts/settlements/pdf", "driver", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		_, _ = w.Write([]byte("%PDF-1.4 demo"))
	})
	route("POST /api/payouts/settlement-adjustments", "", func(w http.ResponseWriter, r *http.Request, _ caller) {
		in := body[struct {
			DriverID string `json:"driver_id"`
			Cents    int64  `json:"amount_cents"`
		}](r)
		a := fakeAdjustment{ID: f.newID(), AmountCents: in.Cents, driver: in.DriverID}
		ff.adjustments = append(ff.adjustments, a)
		reply(w, 201, a)
	})
}

// --- the SIMULATED bank ---

const fakeFee = 25

type fakeTransfer struct {
	Transfer
	settleAt time.Time
	fail     bool
}

type fakeBank struct {
	accounts  map[string]*BankAccount // by owner
	transfers []*fakeTransfer
	entries   map[string][]Entry // by account id, oldest first
	company   string
	failNext  bool
}

func (b *fakeBank) init() {
	b.accounts, b.entries = map[string]*BankAccount{}, map[string][]Entry{}
	b.company = b.account("company", 500_000_000).ID
}

func (b *fakeBank) account(owner string, opening int64) *BankAccount {
	a := b.accounts[owner]
	if a == nil {
		a = &BankAccount{ID: "acc_" + owner, Balance: opening, Available: opening}
		b.accounts[owner] = a
	}
	return a
}

func (b *fakeBank) post(accountID, transferID, kind string, cents int64) {
	for _, a := range b.accounts {
		if a.ID == accountID {
			a.Balance += cents
			a.Available += cents
		}
	}
	b.entries[accountID] = append(b.entries[accountID],
		Entry{Cursor: len(b.entries[accountID]) + 1, TransferID: transferID, Kind: kind, Amount: cents, At: time.Now()})
}

func (b *fakeBank) transfer(from, to string, cents int64, ref string) *fakeTransfer {
	t := &fakeTransfer{Transfer: Transfer{ID: "tr_" + strconv.Itoa(len(b.transfers)+1), From: from, To: to,
		Amount: cents, Fee: fakeFee, Reference: ref, State: "processing"},
		settleAt: time.Now().Add(20 * time.Millisecond), fail: b.failNext}
	b.failNext = false
	b.transfers = append(b.transfers, t)
	return t
}

// record finds the invoice or payout a reference names.
func (f *fakeGateway) record(ref string) (status *string, id string) {
	parts := strings.Split(ref, ":")
	if len(parts) != 3 {
		return nil, ""
	}
	id = parts[1]
	if i := find(f.invoices, func(i *Invoice) bool { return i.ID == id }); i != nil {
		return &i.Status, id
	}
	if p := find(f.payouts, func(p *Payout) bool { return p.ID == id }); p != nil {
		return &p.Status, id
	}
	return nil, id
}

func (f *fakeGateway) outcome(t *fakeTransfer, attempt, record string) {
	status, id := f.record(t.Reference)
	for _, a := range f.features.attempts[id] {
		if a.TransferID == t.ID {
			a.State = attempt
		}
	}
	if status != nil {
		*status = record
	}
}

func (f *fakeGateway) settleDue() {
	b := &f.bank
	for _, t := range b.transfers {
		if t.State != "processing" || time.Now().Before(t.settleAt) {
			continue
		}
		if t.fail {
			t.State = "failed"
			f.outcome(t, "failed", "pending")
			continue
		}
		t.State = "settled"
		b.post(t.From, t.ID, "transfer", -t.Amount)
		b.post(t.To, t.ID, "transfer", t.Amount)
		b.post(b.company, t.ID, "fee", -t.Fee)
		b.post("fees", t.ID, "fee", t.Fee)
		f.outcome(t, "settled", "paid")
	}
}

func (f *fakeGateway) bankRoutes() {
	b := &f.bank
	route := func(pattern string, h func(http.ResponseWriter, *http.Request)) {
		f.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if r.Header.Get("Authorization") != "Bearer "+simBankKey {
				w.WriteHeader(401)
				return
			}
			f.tick()
			h(w, r)
		})
	}
	transfer := func(id string) *fakeTransfer {
		return find(b.transfers, func(t *fakeTransfer) bool { return t.ID == id })
	}
	route("GET /v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		out := []BankAccount{}
		if a := b.accounts[r.URL.Query().Get("owner_ref")]; a != nil {
			out = append(out, *a)
		}
		reply(w, 200, map[string]any{"accounts": out})
	})
	route("POST /v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		in := body[struct {
			Owner   string `json:"owner_ref"`
			Opening int64  `json:"opening_balance_cents"`
		}](r)
		reply(w, 201, b.account(in.Owner, in.Opening))
	})
	route("GET /v1/transfers/{id}", func(w http.ResponseWriter, r *http.Request) {
		t := transfer(r.PathValue("id"))
		if t == nil {
			w.WriteHeader(404)
			return
		}
		reply(w, 200, t.Transfer)
	})
	route("GET /v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		out := []Transfer{}
		for _, t := range b.transfers {
			if t.Reference == r.URL.Query().Get("reference") {
				out = append(out, t.Transfer)
			}
		}
		reply(w, 200, map[string]any{"transfers": out})
	})
	route("GET /v1/accounts/{id}/statement", func(w http.ResponseWriter, r *http.Request) {
		all := b.entries[r.PathValue("id")]
		end := len(all)
		if c, _ := strconv.Atoi(r.URL.Query().Get("cursor")); c > 0 {
			end = min(end, c-1)
		}
		start := max(0, end-f.pageSize)
		lines := slices.Clone(all[start:end])
		slices.Reverse(lines)
		next := ""
		if start > 0 {
			next = strconv.Itoa(start + 1)
		}
		reply(w, 200, map[string]any{"entries": lines, "next_cursor": next})
	})
	route("GET /v1/ledger/check", func(w http.ResponseWriter, _ *http.Request) {
		var total int64
		for _, list := range b.entries {
			for _, e := range list {
				total += e.Amount
			}
		}
		reply(w, 200, map[string]any{"balanced": total == 0, "total_cents": total})
	})
	route("POST /v1/sim/outcome", func(w http.ResponseWriter, _ *http.Request) {
		b.failNext = true
		reply(w, 200, map[string]any{})
	})
	route("POST /v1/sim/transfers/{id}/return", func(w http.ResponseWriter, r *http.Request) {
		t := transfer(r.PathValue("id"))
		if t == nil || t.State != "settled" {
			w.WriteHeader(409)
			return
		}
		t.State = "returned"
		b.post(t.To, t.ID, "return", -t.Amount)
		b.post(t.From, t.ID, "return", t.Amount)
		f.outcome(t, "returned", "payment_returned")
		reply(w, 200, t.Transfer)
	})
}

// --- Keycloak: the sign-in pages and the token endpoint ---

type fakeLogin struct {
	sub, password, session, challenge string
}

func (f *fakeGateway) keycloakRoutes() {
	const realm = "/realms/truckwork"
	// Keycloak names itself as the containers know it.
	const issuer = "http://keycloak:8080" + realm
	ff := &f.features
	sessions := map[string]string{} // session to the PKCE challenge
	signedIn := map[string]*fakeLogin{}
	handle := func(pattern string, h func(http.ResponseWriter, *http.Request)) {
		f.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			h(w, r)
		})
	}
	form := func(w http.ResponseWriter, action, session, field string) {
		fmt.Fprintf(w, `<form action="%s/login-actions/%s?session_code=%s&amp;x=1" method="post"><input name="%s"></form>`,
			issuer, action, session, field)
	}
	handle("GET "+realm+"/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"issuer": issuer})
	})
	handle("GET "+realm+"/protocol/openid-connect/auth", func(w http.ResponseWriter, r *http.Request) {
		id := randomString()
		sessions[id] = r.URL.Query().Get("code_challenge")
		http.SetCookie(w, &http.Cookie{Name: "AUTH_SESSION_ID", Value: id, Path: "/"})
		form(w, "authenticate", id, "password")
	})
	current := func(r *http.Request) (string, bool) {
		id := r.URL.Query().Get("session_code")
		c, err := r.Cookie("AUTH_SESSION_ID")
		_, known := sessions[id]
		return id, known && err == nil && c.Value == id
	}
	handle("POST "+realm+"/login-actions/authenticate", func(w http.ResponseWriter, r *http.Request) {
		id, ok := current(r)
		l := ff.logins[r.PostFormValue("username")]
		f.keycloakSeen = append(f.keycloakSeen, r.PostFormValue("password"))
		if !ok || l == nil || l.password != r.PostFormValue("password") {
			form(w, "authenticate", id, "password")
			return
		}
		signedIn[id] = l
		form(w, "required-action", id, "password-new")
	})
	handle("POST "+realm+"/login-actions/required-action", func(w http.ResponseWriter, r *http.Request) {
		id, ok := current(r)
		l := signedIn[id]
		if !ok || l == nil || r.PostFormValue("password-new") == "" || r.PostFormValue("password-new") != r.PostFormValue("password-confirm") {
			w.WriteHeader(400)
			return
		}
		f.keycloakSeen = append(f.keycloakSeen, r.PostFormValue("password-new"))
		l.password, l.challenge = r.PostFormValue("password-new"), sessions[id]
		code := randomString()
		ff.codes[code] = l
		w.Header().Set("Location", simRedirect+"?code="+code)
		w.WriteHeader(302)
	})
	handle("POST "+realm+"/protocol/openid-connect/token", func(w http.ResponseWriter, r *http.Request) {
		var l *fakeLogin
		switch r.PostFormValue("grant_type") {
		case "authorization_code":
			l = ff.codes[r.PostFormValue("code")]
			sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
			if l != nil && base64.RawURLEncoding.EncodeToString(sum[:]) != l.challenge {
				l = nil
			}
			delete(ff.codes, r.PostFormValue("code"))
		case "refresh_token":
			l = ff.codes["refresh:"+r.PostFormValue("refresh_token")]
		}
		if l == nil || r.PostFormValue("client_id") != oidcClient {
			w.WriteHeader(400)
			return
		}
		access, refresh := "access-"+randomString(), "refresh-"+randomString()
		f.tokens[access] = caller{l.sub, "customer"}
		ff.codes["refresh:"+refresh] = l
		reply(w, 200, map[string]any{"access_token": access, "refresh_token": refresh, "expires_in": 300})
	})
}
