// One audit check per newer feature. Each reads the platform and compares it
// with what the agents did.
package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

const (
	checkMode       = "payments are on or off as asked"
	checkBookings   = "booking requests become exactly the jobs they should"
	checkReasons    = "reject and cancel reasons are on the timeline"
	checkExpiry     = "an expired offer is taken back and cannot be accepted"
	checkPayouts    = "approved expenses are paid once and payout totals add up"
	checkReview     = "disputes hold the invoice, and reviews end confirmed or resolved"
	checkReassigned = "a driver a job was taken from has no access to it"
	checkMessages   = "messages are visible only to the job's driver and staff"
	checkPrivacy    = "customers never see incidents, messages, expenses or suggested charges"
	checkIncidents  = "every reported problem exists once and is resolved"
	checkOrders     = "order progress equals its jobs"
	checkTrucks     = "an unsafe check takes the truck out of service until staff return it"
	checkWaiting    = "suggested waiting charges match the time on site"
	checkSettlement = "settlement totals equal the paid payouts"
	checkLedger     = "the bank ledger balances to zero"
	checkCompany    = "the company balance is what the paid records say"
	checkTransfers  = "every paid record has one settled transfer of its amount, and every transfer a record"
	checkDouble     = "nothing is paid twice"
	checkBehaviours = "every behaviour happened at least once"
)

// view is what the auditor read for one pass.
type view struct {
	jobs     []Job
	byID     map[string]Job
	haul     map[int]Haul
	tickets  map[string]Ticket // by job id
	invoices map[string]Invoice
	payouts  []Payout // of this run's jobs
	expenses []Expense
	run      RunRecord
}

func (s *Sim) haulOf(v view, j Job) Haul {
	n, _ := s.haulNumber(j)
	return v.haul[n]
}

// or skip: a check with nothing to look at says so instead of passing.
func (v verdict) orSkip(name string) Check {
	if v.checked == 0 && len(v.problems) == 0 {
		return Check{name, statusSkip, "nothing to check in this run"}
	}
	return v.check(name)
}

// answers records a problem unless the request is answered with one of want.
func (v *verdict) answers(ctx context.Context, a API, what, method, path, route string, want ...int) {
	v.checked++
	status, err := a.status(ctx, method, path, route, nil)
	switch {
	case err != nil:
		v.add("%s: %v", what, err)
	case !slices.Contains(want, status):
		v.add("%s got %d", what, status)
	}
}

func otherDriver(not ...string) driverIdentity {
	for _, d := range driverCast {
		if !slices.Contains(not, d.ID) {
			return d
		}
	}
	return driverCast[0]
}

func driverByID(id string) (driverIdentity, bool) {
	i := slices.IndexFunc(driverCast, func(d driverIdentity) bool { return d.ID == id })
	if i < 0 {
		return driverIdentity{}, false
	}
	return driverCast[i], true
}

func (s *Sim) customerAPI(id string) API {
	for _, c := range s.customers {
		if c.ID == id {
			return API{s.client, c.Token}
		}
	}
	return API{s.client, tokenCustomer}
}

func (s *Sim) auditFeatures(ctx context.Context, v view) []Check {
	checks := []Check{
		s.auditMode(), s.auditBookings(ctx, v), s.auditReasons(ctx, v), s.auditExpiry(ctx, v),
		s.auditPayouts(ctx, v), s.auditReview(v), s.auditIncidents(ctx, v), s.auditOrders(ctx, v),
		s.auditTrucks(ctx, v), s.auditWaiting(ctx, v), s.auditSettlement(ctx, v),
	}
	if s.authOn {
		checks = append(checks, s.auditReassigned(ctx, v), s.auditMessages(ctx, v), s.auditPrivacy(ctx, v))
	} else {
		for _, name := range []string{checkReassigned, checkMessages, checkPrivacy} {
			checks = append(checks, Check{name, statusSkip, "auth is off: roles and ownership are not enforced"})
		}
	}
	checks = append(checks, s.auditBank(ctx, v)...)
	if s.sc.Script {
		checks = append(checks, s.auditBehaviours())
	}
	return checks
}

func (s *Sim) auditMode() Check {
	want := s.cfg.Payments
	switch {
	case want == "" || want == payAuto:
		return Check{checkMode, statusSkip, "-payments auto"}
	case want != s.mode:
		return Check{checkMode, statusFail, fmt.Sprintf("asked for %s, observed %q", want, s.mode)}
	}
	return Check{checkMode, statusPass, want}
}

func (s *Sim) auditBookings(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	read := func(id string) (Booking, bool) {
		var b Booking
		out.checked++
		if err := admin.get(ctx, "dispatch/booking-requests/"+id, "dispatch/booking-requests/{id}", &b); err != nil {
			out.add("%s: %v", short(id), err)
			return b, false
		}
		return b, true
	}
	for _, h := range v.haul {
		if h.BookingID == "" {
			continue
		}
		if b, ok := read(h.BookingID); ok && (b.Status != "approved" || b.JobID == nil || *b.JobID != h.JobID) {
			out.add("request of job %d is %s with another job", h.N, b.Status)
		}
	}
	for id, want := range v.run.Extras {
		if b, ok := read(id); ok && (b.Status != want || b.JobID != nil) {
			out.add("%s is %s, expected %s without a job", short(id), b.Status, want)
		}
	}
	return out.orSkip(checkBookings)
}

func (s *Sim) auditReasons(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	for _, j := range v.jobs {
		h := s.haulOf(v, j)
		if len(h.Rejections) == 0 && (h.CancelReason == "" || j.Status != stCancelled) {
			continue
		}
		events, err := admin.Timeline(ctx, j.ID)
		if err != nil {
			out.add("%s: %v", short(j.ID), err)
			continue
		}
		have := map[string]int{}
		for _, e := range events {
			have[e.To+" "+e.Reason]++
		}
		for _, reason := range h.Rejections {
			out.checked++
			if have[stRejected+" "+reason]--; have[stRejected+" "+reason] < 0 {
				out.add("%s: rejection %q is missing", short(j.ID), reason)
			}
		}
		if h.CancelReason != "" && j.Status == stCancelled {
			out.checked++
			if have[stCancelled+" "+h.CancelReason] == 0 {
				out.add("%s: cancel reason %q is missing", short(j.ID), h.CancelReason)
			}
		}
	}
	return out.orSkip(checkReasons)
}

func (s *Sim) auditExpiry(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	for _, j := range v.jobs {
		h := s.haulOf(v, j)
		if h.LateAccepted {
			out.add("%s: an offer was accepted after it expired", short(j.ID))
		}
		if !h.Expired {
			continue
		}
		out.checked++
		events, err := admin.Timeline(ctx, j.ID)
		if err != nil {
			out.add("%s: %v", short(j.ID), err)
		} else if !slices.ContainsFunc(events, func(e TimelineEvent) bool {
			return e.From == stOffered && e.To == stPending && e.Reason == "offer_expired" && e.ActorRole == "system"
		}) {
			out.add("%s: no expiry by the system on the timeline", short(j.ID))
		}
	}
	return out.orSkip(checkExpiry)
}

func (s *Sim) auditPayouts(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	expense := map[string]Expense{}
	linked := map[string]int64{}
	count := map[string]int{}
	payout := map[string]Payout{}
	for _, p := range v.payouts {
		payout[p.ID] = p
	}
	for _, e := range v.expenses {
		expense[e.ID] = e
		out.checked++
		switch {
		case e.Status == "submitted":
			out.add("expense %s was never decided", short(e.ID))
		case e.Status == "rejected" && e.PayoutID != nil:
			out.add("rejected expense %s is on a payout", short(e.ID))
		case e.Status == "approved":
			if e.PayoutID == nil {
				out.add("approved expense %s is on no payout", short(e.ID))
				continue
			}
			p, ok := payout[*e.PayoutID]
			switch {
			case !ok:
				out.add("expense %s is on an unknown payout", short(e.ID))
			case p.DriverID != e.DriverID || p.JobID == nil || *p.JobID != e.JobID:
				out.add("expense %s is on another driver's or job's payout", short(e.ID))
			case p.Status != "paid":
				out.add("expense %s is on a payout that is %s", short(e.ID), p.Status)
			}
			linked[*e.PayoutID] += e.AmountCents
			count[*e.PayoutID]++
		}
	}
	for _, h := range v.haul {
		for _, id := range h.Claimed {
			out.checked++
			e, ok := expense[id]
			approved, decided := h.Expenses[id]
			switch {
			case !ok:
				out.add("job %d: a submitted expense is gone", h.N)
			case decided && approved != (e.Status == "approved"):
				out.add("job %d: expense is %s, decided otherwise", h.N, e.Status)
			}
		}
	}
	for _, p := range v.payouts {
		out.checked++
		if p.ExpensesCents != linked[p.ID] {
			out.add("payout %s carries %d cents of expenses, its expenses are %d", short(p.ID), p.ExpensesCents, linked[p.ID])
		}
		if p.total() != toCents(p.Amount)+p.ExpensesCents {
			out.add("payout %s total %d is not amount plus expenses", short(p.ID), p.total())
		}
		if p.Kind == "expenses" {
			j := v.byID[*p.JobID]
			if count[p.ID] == 0 {
				out.add("payout %s is for expenses and has none", short(p.ID))
			}
			removed := slices.ContainsFunc(s.haulOf(v, j).OldDrivers, func(id string) bool { return id == p.DriverID })
			if j.Status != stCancelled && j.driver() == p.DriverID && !removed {
				out.add("payout %s is separate though its driver completes the job", short(p.ID))
			}
		}
	}
	// A driver reads only their own claims and receipts.
	if s.authOn && len(v.expenses) > 0 {
		e := v.expenses[0]
		other := API{s.client, otherDriver(e.DriverID).Token}
		list, err := other.Expenses(ctx, "", s.since())
		if err != nil {
			out.add("%v", err)
		} else if slices.ContainsFunc(list, func(x Expense) bool { return x.DriverID == e.DriverID }) {
			out.add("a driver lists another driver's expenses")
		}
		if e.HasReceipt {
			out.answers(ctx, other, "another driver's receipt", http.MethodGet, "payouts/expenses/"+e.ID+"/receipt",
				"payouts/expenses/{id}/receipt", http.StatusNotFound)
			out.answers(ctx, admin, "the receipt", http.MethodGet, "payouts/expenses/"+e.ID+"/receipt",
				"payouts/expenses/{id}/receipt", http.StatusOK)
		}
	}
	return out.check(checkPayouts)
}

func (s *Sim) auditReview(v view) Check {
	var out verdict
	for _, j := range v.jobs {
		h := s.haulOf(v, j)
		if h.HeldPaid {
			out.add("%s: a held invoice could be paid", short(j.ID))
		}
		if h.Review == reviewNone {
			continue
		}
		out.checked++
		t, inv := v.tickets[j.ID], v.invoices[j.ID]
		if inv.OnHold {
			out.add("%s: the invoice is still held", short(j.ID))
		}
		switch h.Review {
		case reviewConfirm:
			if t.ReviewStatus != "confirmed" {
				out.add("%s: ticket is %q, was confirmed", short(j.ID), t.ReviewStatus)
			}
		case reviewDispute:
			if !h.HeldSeen {
				out.add("%s: the dispute did not hold the invoice", short(j.ID))
			}
			if t.ReviewStatus != "resolved" || t.ResolvedOutcome != h.Outcome {
				out.add("%s: ticket is %q %q, resolved as %q", short(j.ID), t.ReviewStatus, t.ResolvedOutcome, h.Outcome)
			}
		}
	}
	return out.orSkip(checkReview)
}

// removed calls fn for every job that has a driver it was taken from and who
// does not have it again.
func (s *Sim) removed(v view, fn func(Job, Haul, driverIdentity)) {
	for _, j := range v.jobs {
		h := s.haulOf(v, j)
		for _, id := range h.OldDrivers {
			if d, ok := driverByID(id); ok && id != j.driver() {
				fn(j, h, d)
			}
		}
	}
}

func (s *Sim) auditReassigned(ctx context.Context, v view) Check {
	var out verdict
	s.removed(v, func(j Job, _ Haul, d driverIdentity) {
		old := API{s.client, d.Token}
		job := "dispatch/jobs/" + j.ID
		who := short(j.ID) + ": " + d.Name
		for _, p := range []struct{ path, route string }{
			{job, "dispatch/jobs/{id}"}, {job + "/timeline", "dispatch/jobs/{id}/timeline"},
			{job + "/messages", "dispatch/jobs/{id}/messages"}, {job + "/incidents", "dispatch/jobs/{id}/incidents"},
		} {
			out.answers(ctx, old, who+" "+p.route, http.MethodGet, p.path, p.route, http.StatusNotFound)
		}
		if t, ok := v.tickets[j.ID]; ok {
			out.answers(ctx, old, who+" ticket", http.MethodGet, "tickets/tickets/"+t.ID, "tickets/tickets/{id}", http.StatusNotFound)
		}
		mine, err := old.Payouts(ctx, s.since())
		if err != nil {
			out.add("%s: %v", who, err)
		} else if slices.ContainsFunc(mine, func(p Payout) bool { return p.Kind != "expenses" && p.JobID != nil && *p.JobID == j.ID }) {
			out.add("%s still sees the job's payout", who)
		}
	})
	return out.orSkip(checkReassigned)
}

func (s *Sim) auditMessages(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	for _, j := range v.jobs {
		h := s.haulOf(v, j)
		if len(h.Messages) == 0 {
			continue
		}
		read := func(a API) []string {
			msgs, err := a.Messages(ctx, j.ID)
			if err != nil {
				out.add("%s: %v", short(j.ID), err)
			}
			ids := make([]string, len(msgs))
			for i, m := range msgs {
				ids[i] = m.ID
			}
			return ids
		}
		staff := read(admin)
		for _, id := range h.Messages {
			out.checked++
			if !slices.Contains(staff, id) {
				out.add("%s: staff do not see a message", short(j.ID))
			}
		}
		if d, ok := driverByID(j.driver()); ok {
			seen := read(API{s.client, d.Token})
			for _, id := range h.OldMessages {
				out.checked++
				if slices.Contains(seen, id) {
					out.add("%s: %s sees a message from before the job was theirs", short(j.ID), d.Name)
				}
			}
			if len(h.OldDrivers) == 0 {
				for _, id := range h.Messages {
					if !slices.Contains(seen, id) {
						out.add("%s: %s does not see a message of their job", short(j.ID), d.Name)
					}
				}
			}
		}
		stranger := otherDriver(append(slices.Clone(h.OldDrivers), j.driver())...)
		out.answers(ctx, API{s.client, stranger.Token}, short(j.ID)+": another driver reading messages",
			http.MethodGet, "dispatch/jobs/"+j.ID+"/messages", "dispatch/jobs/{id}/messages", http.StatusNotFound)
	}
	return out.orSkip(checkMessages)
}

func (s *Sim) auditPrivacy(ctx context.Context, v view) Check {
	var out verdict
	for _, c := range s.customers {
		api := API{s.client, c.Token}
		out.answers(ctx, api, c.Name+" listing expenses", http.MethodGet, "payouts/expenses", "payouts/expenses", http.StatusForbidden)
		invoices, err := api.Invoices(ctx, s.since())
		if err != nil {
			out.add("%s: %v", c.Name, err)
			continue
		}
		for _, inv := range invoices {
			out.checked++
			if inv.DetentionSuggestedCents != nil || inv.DetentionMinutes != nil || inv.Disputed {
				out.add("%s sees staff fields on an invoice", c.Name)
			}
			if inv.CustomerID != nil && *inv.CustomerID != c.ID {
				out.add("%s sees another customer's invoice", c.Name)
			}
		}
	}
	for _, j := range v.jobs {
		h := s.haulOf(v, j)
		owner := s.customerAPI(j.CustomerID)
		job := "dispatch/jobs/" + j.ID
		id := short(j.ID)
		if len(h.Incidents) > 0 {
			out.answers(ctx, owner, id+": customer reading incidents", http.MethodGet, job+"/incidents", "dispatch/jobs/{id}/incidents", http.StatusNotFound)
		}
		if len(h.Messages) > 0 {
			out.answers(ctx, owner, id+": customer reading messages", http.MethodGet, job+"/messages", "dispatch/jobs/{id}/messages", http.StatusNotFound)
		}
		out.answers(ctx, owner, id+": customer reading the waiting charge", http.MethodGet, job+"/detention", "dispatch/jobs/{id}/detention", http.StatusForbidden)
		mine, err := owner.Job(ctx, j.ID)
		if err != nil {
			out.add("%s: %v", id, err)
		} else if mine.OpenIncidents != nil || mine.UnreadMessages != nil {
			out.add("%s: the customer's job shows staff counters", id)
		}
		events, err := owner.Timeline(ctx, j.ID)
		if err != nil {
			out.add("%s: %v", id, err)
		}
		if slices.ContainsFunc(events, func(e TimelineEvent) bool { return e.DriverID != "" || e.Note != "" }) {
			out.add("%s: the customer's timeline names a driver or a note", id)
		}
		if i := slices.IndexFunc(s.customers, func(c customerIdentity) bool { return c.ID != j.CustomerID }); i >= 0 {
			out.answers(ctx, API{s.client, s.customers[i].Token}, id+": another customer reading the job",
				http.MethodGet, job, "dispatch/jobs/{id}", http.StatusNotFound)
		}
	}
	return out.orSkip(checkPrivacy)
}

func (s *Sim) auditIncidents(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	for _, j := range v.jobs {
		h := s.haulOf(v, j)
		if len(h.Incidents) == 0 {
			continue
		}
		list, err := admin.Incidents(ctx, j.ID)
		if err != nil {
			out.add("%s: %v", short(j.ID), err)
			continue
		}
		if len(list) != len(h.Incidents) {
			out.add("%s has %d problems, %d were reported", short(j.ID), len(list), len(h.Incidents))
		}
		for _, i := range list {
			out.checked++
			if !slices.Contains(h.Incidents, i.ID) {
				out.add("%s has a problem nobody reported", short(j.ID))
			}
			if i.Status != "resolved" {
				out.add("%s: a problem is still %s", short(j.ID), i.Status)
			}
			if i.HasPhoto {
				out.answers(ctx, admin, short(j.ID)+": the problem photo", http.MethodGet, "dispatch/incidents/"+i.ID+"/photo",
					"dispatch/incidents/{id}/photo", http.StatusOK)
			}
		}
		if s.authOn {
			stranger := otherDriver(append(slices.Clone(h.OldDrivers), j.driver())...)
			out.answers(ctx, API{s.client, stranger.Token}, short(j.ID)+": another driver reading problems",
				http.MethodGet, "dispatch/jobs/"+j.ID+"/incidents", "dispatch/jobs/{id}/incidents", http.StatusNotFound)
		}
	}
	return out.orSkip(checkIncidents)
}

func (s *Sim) auditOrders(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	for id, rec := range v.run.Orders {
		var o Order
		out.checked++
		if err := admin.get(ctx, "dispatch/orders/"+id, "dispatch/orders/{id}", &o); err != nil {
			out.add("%s: %v", short(id), err)
			continue
		}
		var completed, active, pending, cancelled int
		numbers := map[int]bool{}
		for _, load := range o.Jobs {
			j, ok := v.byID[load.ID]
			if !ok || j.OrderID == nil || *j.OrderID != id || j.Status != load.Status {
				out.add("%s: load %d does not match its job", short(id), load.LoadNumber)
				continue
			}
			numbers[load.LoadNumber] = true
			switch j.Status {
			case stCompleted:
				completed++
			case stCancelled:
				cancelled++
			case stPending, stRejected:
				pending++
			default:
				active++
			}
		}
		if len(o.Jobs) != o.LoadsOrdered || len(numbers) != o.LoadsOrdered {
			out.add("%s has %d jobs for %d loads", short(id), len(o.Jobs), o.LoadsOrdered)
		}
		if o.LoadsCompleted != completed || o.LoadsActive != active || o.LoadsPending != pending || o.LoadsCancelled != cancelled {
			out.add("%s says %d/%d/%d/%d, its jobs %d/%d/%d/%d", short(id),
				o.LoadsCompleted, o.LoadsActive, o.LoadsPending, o.LoadsCancelled, completed, active, pending, cancelled)
		}
		want := "open"
		switch {
		case rec.Cancelled:
			want = "cancelled"
		case active+pending == 0 && completed > 0:
			want = "completed"
		case active+pending == 0:
			want = "cancelled" // every load was called off
		}
		if o.Status != want {
			out.add("%s is %s, expected %s", short(id), o.Status, want)
		}
		if !s.authOn {
			continue
		}
		var mine Order
		if err := s.customerAPI(rec.CustomerID).get(ctx, "dispatch/orders/"+id, "dispatch/orders/{id}", &mine); err != nil {
			out.add("%s: owner: %v", short(id), err)
		} else if mine.LoadsCompleted != o.LoadsCompleted {
			out.add("%s: the customer sees other progress", short(id))
		}
		if i := slices.IndexFunc(s.customers, func(c customerIdentity) bool { return c.ID != rec.CustomerID }); i >= 0 {
			out.answers(ctx, API{s.client, s.customers[i].Token}, short(id)+": another customer reading the order",
				http.MethodGet, "dispatch/orders/"+id, "dispatch/orders/{id}", http.StatusNotFound)
		}
	}
	if len(v.run.Schedules) > 0 {
		var list struct {
			Schedules []Schedule `json:"order_schedules"`
		}
		if err := admin.get(ctx, "dispatch/order-schedules", "dispatch/order-schedules", &list); err != nil {
			out.add("%v", err)
		}
		for _, id := range v.run.Schedules {
			out.checked++
			if !slices.ContainsFunc(list.Schedules, func(sc Schedule) bool { return sc.ID == id && !sc.Active }) {
				out.add("schedule %s is not listed as paused", short(id))
			}
		}
	}
	return out.orSkip(checkOrders)
}

func (s *Sim) auditTrucks(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	for _, me := range driverCast {
		id := s.trucks[me.ID]
		recorded := v.run.Inspections[id]
		if len(recorded) == 0 {
			continue
		}
		path := "trucks/trucks/" + id + "/inspections"
		list, err := listAll[Inspection](ctx, admin, path, "trucks/trucks/{id}/inspections", "inspections", nil)
		if err != nil {
			out.add("%s: %v", me.Name, err)
			continue
		}
		for _, want := range recorded {
			out.checked++
			if !slices.ContainsFunc(list, func(i Inspection) bool { return i.ID == want }) {
				out.add("%s: a check is missing from the truck", me.Name)
			}
		}
		if v.run.Unsafe[id] {
			var t Truck
			out.checked++
			if err := admin.get(ctx, "trucks/trucks/"+id, "trucks/trucks/{id}", &t); err != nil {
				out.add("%s: %v", me.Name, err)
			} else if t.Status == "maintenance" {
				out.add("%s: the truck was not returned to service", me.Name)
			}
			if !v.run.SeenDown[id] {
				out.add("%s: the unsafe truck was never out of service", me.Name)
			}
		}
		if s.authOn {
			out.answers(ctx, API{s.client, otherDriver(me.ID).Token}, "another driver reading checks", http.MethodGet, path,
				"trucks/trucks/{id}/inspections", http.StatusNotFound)
			out.answers(ctx, API{s.client, tokenCustomer}, "a customer reading checks", http.MethodGet, path,
				"trucks/trucks/{id}/inspections", http.StatusForbidden)
		}
	}
	return out.orSkip(checkTrucks)
}

func (s *Sim) auditWaiting(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	for _, j := range v.jobs {
		if j.Status != stCompleted {
			continue
		}
		id := short(j.ID)
		var d Detention
		if err := admin.get(ctx, "dispatch/jobs/"+j.ID+"/detention", "dispatch/jobs/{id}/detention", &d); err != nil {
			out.add("%s: %v", id, err)
			continue
		}
		out.checked++
		if d.Running || d.OnSiteMinutes < 1 || d.BillableMinutes != max(0, d.OnSiteMinutes-d.FreeMinutes) {
			out.add("%s: waited %d minutes, %d billable, running %t", id, d.OnSiteMinutes, d.BillableMinutes, d.Running)
		}
		matches := func(what string, got *int64, want int64) {
			switch {
			case want == 0 && got != nil && *got != 0:
				out.add("%s: %s suggests %d cents, nothing is due", id, what, *got)
			case want != 0 && (got == nil || *got != want):
				out.add("%s: %s does not suggest the %d cents due", id, what, want)
			}
		}
		if inv, ok := v.invoices[j.ID]; ok {
			matches("the invoice", inv.DetentionSuggestedCents, d.CustomerCents)
		}
		for _, p := range v.payouts {
			if p.Kind == "expenses" || p.JobID == nil || *p.JobID != j.ID {
				continue
			}
			matches("the payout", p.DetentionSuggestedCents, d.DriverCents)
			if me, ok := driverByID(p.DriverID); ok && s.authOn {
				var mine Payout
				if err := (API{s.client, me.Token}).get(ctx, "payouts/payouts/"+p.ID, "payouts/payouts/{id}", &mine); err != nil {
					out.add("%s: %v", id, err)
				} else if mine.DetentionSuggestedCents != nil || mine.DetentionMinutes != nil {
					out.add("%s: the driver sees the suggested charge", id)
				}
			}
		}
	}
	return out.orSkip(checkWaiting)
}

func (s *Sim) auditSettlement(ctx context.Context, v view) Check {
	var out verdict
	admin := API{s.client, tokenAdmin}
	for _, me := range driverCast {
		query := "?driver_id=" + me.ID + "&" + s.statementRange()
		var st Settlement
		if err := admin.get(ctx, "payouts/settlements"+query, "payouts/settlements", &st); err != nil {
			out.add("%s: %v", me.Name, err)
			continue
		}
		var amount, expenses, adjustments int64
		lines := map[string][]int{}
		for i, l := range st.Lines {
			amount, expenses = amount+l.AmountCents, expenses+l.ExpensesCents
			lines[l.PayoutID] = append(lines[l.PayoutID], i)
		}
		for _, a := range st.Adjustments {
			adjustments += a.AmountCents
		}
		out.checked++
		t := st.Totals
		if t.AmountCents != amount || t.ExpensesCents != expenses || t.AdjustmentsCents != adjustments ||
			t.TotalCents != amount+expenses+adjustments {
			out.add("%s: totals do not add up", me.Name)
		}
		for _, p := range v.payouts {
			if p.DriverID != me.ID {
				continue
			}
			at := lines[p.ID]
			switch {
			case p.Status != "paid" && len(at) > 0:
				out.add("%s: payout %s is %s and on the statement", me.Name, short(p.ID), p.Status)
			case p.Status == "paid":
				out.checked++
				if len(at) != 1 || st.Lines[at[0]].AmountCents != toCents(p.Amount) || st.Lines[at[0]].ExpensesCents != p.ExpensesCents {
					out.add("%s: paid payout %s is not on the statement once with its amounts", me.Name, short(p.ID))
				}
			}
		}
		for id, driver := range v.run.Adjustments {
			if driver == me.ID && !slices.ContainsFunc(st.Adjustments, func(a struct {
				ID          string `json:"id"`
				AmountCents int64  `json:"amount_cents"`
			}) bool {
				return a.ID == id
			}) {
				out.add("%s: an adjustment is missing", me.Name)
			}
		}
		// The driver gets their own, whatever they ask for.
		own := API{s.client, me.Token}
		var mine Settlement
		ask := "?driver_id=" + otherDriver(me.ID).ID + "&" + s.statementRange()
		if !s.authOn {
			ask = query
		}
		if err := own.get(ctx, "payouts/settlements"+ask, "payouts/settlements", &mine); err != nil {
			out.add("%s: %v", me.Name, err)
		} else if mine.Totals != st.Totals {
			out.add("%s: the driver's own statement differs", me.Name)
		}
		var pdf []byte
		if err := own.get(ctx, "payouts/settlements/pdf"+query, "payouts/settlements/pdf", &pdf); err != nil {
			out.add("%s: %v", me.Name, err)
		} else if !strings.HasPrefix(string(pdf), "%PDF") {
			out.add("%s: the statement is not a PDF", me.Name)
		}
	}
	return out.check(checkSettlement)
}

// record is one thing that is paid for through the bank.
type record struct {
	kind, id, status string
	cents            int64
}

func (s *Sim) auditBank(ctx context.Context, v view) []Check {
	names := []string{checkLedger, checkCompany, checkTransfers, checkDouble}
	all := func(status, why string) []Check {
		out := make([]Check, len(names))
		for i, n := range names {
			out[i] = Check{n, status, why}
		}
		return out
	}
	switch {
	case s.mode != paySim:
		return all(statusSkip, "payments are off")
	case !s.bankOK:
		return all(statusFail, "payments are on and the bank was not reachable")
	}

	var ledger, company, transfers, double verdict
	balanced, total, err := s.bank.Ledger(ctx)
	ledger.checked = 1
	if err != nil {
		ledger.add("%v", err)
	} else if !balanced || total != 0 {
		ledger.add("balanced=%t total=%d cents", balanced, total)
	}

	var records []record
	for _, inv := range v.invoices {
		records = append(records, record{"invoice", inv.ID, inv.Status, toCents(inv.Amount)})
	}
	for _, p := range v.payouts {
		records = append(records, record{"payout", p.ID, p.Status, p.total()})
	}

	admin := API{s.client, tokenAdmin}
	known := map[string]bool{} // transfers that belong to a payment of a record
	expected := s.company
	for _, r := range records {
		attempts, err := admin.Attempts(ctx, r.kind, r.id)
		if err != nil {
			transfers.add("%s %s: %v", r.kind, short(r.id), err)
			continue
		}
		settled, active := 0, 0
		for _, a := range attempts {
			if a.State == "settled" || a.State == "processing" {
				active++
			}
			if a.TransferID == "" {
				if a.State == "settled" {
					transfers.add("%s %s settled without a transfer", r.kind, short(r.id))
				}
				continue
			}
			known[a.TransferID] = true
			t, err := s.bank.Transfer(ctx, a.TransferID)
			if err != nil {
				transfers.add("%s %s: %v", r.kind, short(r.id), err)
				continue
			}
			if t.State != a.State {
				transfers.add("%s %s: attempt %s, transfer %s", r.kind, short(r.id), a.State, t.State)
			}
			if a.State != "settled" {
				continue
			}
			settled++
			if t.Amount != r.cents {
				transfers.add("%s %s is %d cents, its transfer %d", r.kind, short(r.id), r.cents, t.Amount)
			}
			same, err := s.bank.ByReference(ctx, t.Reference)
			if err != nil || len(same) != 1 || !strings.HasPrefix(t.Reference, r.kind+":"+r.id+":") {
				transfers.add("%s %s: reference %q does not name one transfer of it", r.kind, short(r.id), t.Reference)
			}
		}
		double.checked++
		if active > 1 {
			double.add("%s %s has %d payments under way or settled", r.kind, short(r.id), active)
		}
		transfers.checked++
		if r.status == "paid" {
			if settled != 1 {
				transfers.add("%s %s is paid with %d settled transfers", r.kind, short(r.id), settled)
			}
			if r.kind == "invoice" {
				expected += r.cents
			} else {
				expected -= r.cents
			}
		} else if settled > 0 {
			transfers.add("%s %s is %s with a settled transfer", r.kind, short(r.id), r.status)
		}
	}
	for _, h := range v.haul {
		if h.DoublePaid {
			double.add("job %d: a second tap started another payment", h.N)
		}
	}

	account, found, err := s.bank.Company(ctx)
	if err != nil || !found {
		company.add("no company account: %v", err)
	} else {
		entries, err := s.bank.StatementSince(ctx, account.ID, s.bankStart)
		if err != nil {
			company.add("%v", err)
		}
		settledFor := map[string]int{}
		seen := map[string]bool{}
		for _, e := range entries {
			if e.Kind == "fee" {
				expected += e.Amount // negative
			}
			if e.TransferID == "" || seen[e.TransferID] {
				continue
			}
			seen[e.TransferID] = true
			t, err := s.bank.Transfer(ctx, e.TransferID)
			if err != nil {
				transfers.add("%v", err)
				continue
			}
			ref := strings.Split(t.Reference, ":")
			if t.State == "settled" && len(ref) == 3 {
				settledFor[ref[0]+" "+short(ref[1])]++
			}
			if known[t.ID] {
				continue
			}
			// Not a record of this run: it must at least be somebody's.
			owned := false
			if len(ref) == 3 && (ref[0] == "invoice" || ref[0] == "payout") {
				attempts, err := admin.Attempts(ctx, ref[0], ref[1])
				owned = err == nil && slices.ContainsFunc(attempts, func(a Attempt) bool { return a.TransferID == t.ID })
			}
			if !owned {
				transfers.add("transfer %s belongs to no record", t.ID)
			}
		}
		for what, n := range settledFor {
			if n > 1 {
				double.add("%s has %d settled transfers", what, n)
			}
		}
		company.checked = 1
		if account.Balance != expected {
			company.add("balance %d cents, opening plus paid invoices minus paid payouts and fees is %d", account.Balance, expected)
		}
	}
	return []Check{ledger.check(checkLedger), company.check(checkCompany), transfers.check(checkTransfers), double.check(checkDouble)}
}

// The behaviours of a full day.
var (
	everyRun = []string{
		"booking_approved", "booking_declined", "booking_withdrawn", "phone_booking", "order_loads", "order_cancelled",
		"order_schedule", "duty_off", "duty_on", "offer_rejected_reason", "offer_expired", "job_cancelled_reason",
		"suggested_used", "incident", "incident_resolved", "reassigned", "inspection", "unsafe_truck",
		"truck_returned", "message_driver", "message_staff", "expense_approved", "expense_rejected",
		"ticket_confirmed", "ticket_disputed", "dispute_resolved", "settlement_read", "adjustment",
	}
	withPayments = []string{"pay_invoice", "paid_late", "unfunded_retry", "double_tap_pay", "payment_returned"}
)

func (s *Sim) auditBehaviours() Check {
	want := everyRun
	if s.mode == paySim {
		want = append(slices.Clone(want), withPayments...)
	}
	done := s.rec.Done()
	var out verdict
	for _, b := range want {
		out.checked++
		if done[b] == 0 {
			out.add("%s never happened", b)
		}
	}
	if len(out.problems) > 0 {
		return Check{checkBehaviours, statusFail, strings.Join(out.problems, "; ")}
	}
	return out.check(checkBehaviours)
}
