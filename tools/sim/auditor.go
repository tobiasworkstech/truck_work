package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	statusPass = "PASS"
	statusFail = "FAIL"
	statusSkip = "SKIP"
)

// Check is one audit result.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

const (
	checkBooked    = "every requested haul has exactly one job"
	checkTerminal  = "no job left non-terminal"
	checkTickets   = "every accepted job has exactly one ticket"
	checkMoney     = "every completed job has one invoice and one paid payout to who completed it, amounts as billed"
	checkCancelled = "cancelled jobs have no invoice or payout"
	checkHistory   = "every trip has tracking history"
	checkCustomer  = "customer sees own invoices with the amount"
	checkDriverACL = "a driver cannot read another driver's job"
	checkCustList  = "a customer cannot list drivers"
	checkCustJob   = "a customer cannot create a job"
	checkOnce      = "every status change happens once"
	checkRetap     = "a completed ticket cannot be completed again"
	checkPhotos    = "ticket photo links work through the gateway"
	checkRejCancel = "a rejected job can be cancelled"
)

type verdict struct {
	checked  int
	problems []string
}

func (v *verdict) add(format string, args ...any) {
	v.problems = append(v.problems, fmt.Sprintf(format, args...))
}

func (v verdict) check(name string) Check {
	if len(v.problems) == 0 {
		return Check{name, statusPass, fmt.Sprintf("%d checked", v.checked)}
	}
	shown := v.problems[:min(len(v.problems), 4)]
	detail := strings.Join(shown, "; ")
	if more := len(v.problems) - len(shown); more > 0 {
		detail += fmt.Sprintf("; and %d more", more)
	}
	return Check{name, statusFail, detail}
}

// audit reads the outcome through the API. Consumers are asynchronous, so it
// repeats until everything passes or the deadline, and then looks once more
// for records that should not appear.
func (s *Sim) audit(ctx context.Context) []Check {
	deadline := time.Now().Add(s.cfg.AuditWait)
	s.log("auditor", "start", "", "checking through the API")
	for {
		checks := s.auditOnce(ctx)
		ok := !slices.ContainsFunc(checks, func(c Check) bool { return c.Status == statusFail })
		if ok {
			if sleep(ctx, s.cfg.AuditSettle) {
				checks = s.auditOnce(ctx)
			}
			return checks
		}
		if time.Now().After(deadline) || !sleep(ctx, 10*s.cfg.MinTick) {
			return checks
		}
	}
}

func (s *Sim) auditOnce(ctx context.Context) []Check {
	admin := API{s.client, tokenAdmin}
	jobs, err := s.runJobs(ctx, admin, "")
	var tickets []Ticket
	var invoices []Invoice
	var payouts []Payout
	if err == nil {
		tickets, err = admin.Tickets(ctx, s.since())
	}
	if err == nil {
		invoices, err = admin.Invoices(ctx, s.since())
	}
	if err == nil {
		payouts, err = admin.Payouts(ctx, s.since())
	}
	var expenses []Expense
	if err == nil {
		expenses, err = admin.Expenses(ctx, "", s.since())
	}
	if err != nil {
		return []Check{{"read the run through the API", statusFail, err.Error()}}
	}

	hauls := s.rec.Hauls()
	byN := map[int][]Job{}
	byID := map[string]Job{}
	for _, j := range jobs {
		n, _ := s.haulNumber(j)
		byN[n] = append(byN[n], j)
		byID[j.ID] = j
	}
	ticketCount := map[string]int{}
	ticketOf := map[string]Ticket{}
	for _, t := range tickets {
		ticketCount[t.JobID]++
		ticketOf[t.JobID] = t
	}
	invoiceFor := map[string][]Invoice{}
	for _, i := range invoices {
		if i.JobID != nil {
			invoiceFor[*i.JobID] = append(invoiceFor[*i.JobID], i)
		}
	}
	payoutFor := map[string][]Payout{}
	v := view{jobs: jobs, byID: byID, tickets: ticketOf, invoices: map[string]Invoice{}, run: s.rec.RunRecord()}
	for _, p := range payouts {
		if p.JobID == nil {
			continue
		}
		if _, ours := byID[*p.JobID]; ours {
			v.payouts = append(v.payouts, p)
		}
		if p.Kind != "expenses" { // those are for claims, not for the job
			payoutFor[*p.JobID] = append(payoutFor[*p.JobID], p)
		}
	}
	for id := range byID {
		if list := invoiceFor[id]; len(list) > 0 {
			v.invoices[id] = list[0]
		}
	}
	for _, e := range expenses {
		if _, ours := byID[e.JobID]; ours {
			v.expenses = append(v.expenses, e)
		}
	}

	var booked, term, tick, mon, canc, hist, cust, once, retap, photos, rejected verdict
	haulByN := map[int]Haul{}
	for _, h := range hauls {
		haulByN[h.N] = h
	}
	for n := 1; n <= s.cfg.Jobs; n++ {
		booked.checked++
		if len(byN[n]) != 1 {
			booked.add("request %d has %d jobs", n, len(byN[n]))
		}
	}
	v.haul = haulByN
	lists := map[string][]Invoice{}
	for _, c := range s.customers {
		list, err := (API{s.client, c.Token}).Invoices(ctx, s.since())
		if err != nil {
			cust.add("list of %s: %v", c.Name, err)
		}
		lists[c.ID] = list
	}
	wantInvoice := "pending"
	if s.mode == paySim {
		wantInvoice = "paid"
	}
	for _, j := range jobs {
		n, _ := s.haulNumber(j)
		h := haulByN[n]
		id := short(j.ID)
		once.checked++
		s.auditTimeline(ctx, admin, j, &once)
		retap.checked += h.TicketRetaps
		if h.TicketRetapAccepted {
			retap.add("%s: the second close was accepted", id)
		}
		if j.Status == stCancelled {
			rejected.checked++
		}
		if h.RejectedCancelRefused {
			rejected.add("%s: cancelling while rejected was refused", id)
		}
		term.checked++
		if !terminal(j.Status) {
			term.add("%s is %s", id, j.Status)
		}
		if h.Accepted || j.Status == stCompleted {
			tick.checked++
			if ticketCount[j.ID] != 1 {
				tick.add("%s has %d tickets", id, ticketCount[j.ID])
			} else if j.Status == stCompleted && ticketOf[j.ID].DriverID != j.driver() {
				tick.add("%s: the ticket is not the completing driver's", id)
			}
		}
		// A job cancelled before the first position was sent is no trip.
		if len(h.Pings) > 0 || j.Status == stCompleted {
			hist.checked++
			s.auditHistory(ctx, admin, j.ID, h, &hist)
		}
		switch j.Status {
		case stCancelled:
			canc.checked++
			if len(invoiceFor[j.ID])+len(payoutFor[j.ID]) > 0 {
				canc.add("%s has %d invoices and %d payouts", id, len(invoiceFor[j.ID]), len(payoutFor[j.ID]))
			}
		case stCompleted:
			mon.checked++
			inv, pay := invoiceFor[j.ID], payoutFor[j.ID]
			if len(inv) != 1 || len(pay) != 1 {
				mon.add("%s has %d invoices and %d payouts", id, len(inv), len(pay))
				continue
			}
			if !h.Priced {
				mon.add("%s was never priced", id)
			} else if !sameMoney(inv[0].Amount, h.InvoiceAmount) || inv[0].Status != wantInvoice {
				mon.add("%s invoice is %s %s, billed %s", id, inv[0].Status, money(inv[0].Amount), money(h.InvoiceAmount))
			}
			if pay[0].Status != "paid" || !sameMoney(pay[0].Amount, h.PayoutAmount) || pay[0].DriverID != j.driver() {
				mon.add("%s payout is %s %s to %s, expected paid %s to %s", id, pay[0].Status, money(pay[0].Amount),
					short(pay[0].DriverID), money(h.PayoutAmount), short(j.driver()))
			}
			cust.checked++
			got, err := s.customerAPI(j.CustomerID).Invoice(ctx, inv[0].ID)
			switch {
			case err != nil:
				cust.add("%s: %v", id, err)
			case !sameMoney(got.Amount, h.InvoiceAmount) || got.Amount <= 0:
				cust.add("%s shows %s, billed %s", id, money(got.Amount), money(h.InvoiceAmount))
			case !slices.ContainsFunc(lists[j.CustomerID], func(i Invoice) bool { return i.ID == inv[0].ID }):
				cust.add("%s invoice is missing from the customer's list", id)
			}
		}
	}

	s.auditPhotos(ctx, admin, tickets, byID, &photos)
	// And the customer who owns the job can load them too.
	for _, c := range s.customers {
		own := map[string]Job{}
		for id, j := range byID {
			if j.CustomerID == c.ID {
				own[id] = j
			}
		}
		s.auditPhotos(ctx, API{s.client, c.Token}, tickets, own, &photos)
	}

	own := cust.check(checkCustomer)
	if !s.authOn && own.Status == statusPass {
		own = Check{checkCustomer, statusSkip, "amounts match, but ownership is not enforced with auth off"}
	}
	checks := []Check{
		booked.check(checkBooked), term.check(checkTerminal), tick.check(checkTickets),
		mon.check(checkMoney), canc.check(checkCancelled), hist.check(checkHistory), own,
		once.check(checkOnce), retap.check(checkRetap), photos.check(checkPhotos), rejected.check(checkRejCancel),
	}
	checks = append(checks, s.auditAccess(ctx, jobs)...)
	return append(checks, s.auditFeatures(ctx, v)...)
}

func sameMoney(a, b float64) bool { return math.Abs(a-b) < 0.005 }

// auditTimeline requires that no repeated request left a second transition. An
// offer may follow an offer: that is a re-offer.
func (s *Sim) auditTimeline(ctx context.Context, admin API, j Job, v *verdict) {
	events, err := admin.Timeline(ctx, j.ID)
	if err != nil {
		v.add("%s: %v", short(j.ID), err)
		return
	}
	completions := 0
	for _, e := range events {
		if e.From == e.To && e.To != stOffered {
			v.add("%s went %s to %s", short(j.ID), e.From, e.To)
		}
		if e.To == stCompleted {
			completions++
		}
	}
	if j.Status == stCompleted && completions != 1 {
		v.add("%s was completed %d times", short(j.ID), completions)
	}
}

// auditPhotos requires every photo of the run's tickets to be a gateway path
// that loads.
func (s *Sim) auditPhotos(ctx context.Context, as API, tickets []Ticket, run map[string]Job, v *verdict) {
	for _, t := range tickets {
		if _, ours := run[t.JobID]; !ours {
			continue
		}
		_, urls, err := as.Ticket(ctx, t.ID)
		if err != nil {
			v.add("%s: %v", short(t.JobID), err)
			continue
		}
		if len(urls) != len(t.PhotoKeys) {
			v.add("%s has %d photos and %d links", short(t.JobID), len(t.PhotoKeys), len(urls))
		}
		for _, u := range urls {
			v.checked++
			if !strings.HasPrefix(u, "/api/tickets/") {
				v.add("%s: link is not a gateway path", short(t.JobID))
			} else if err := as.Photo(ctx, u); err != nil {
				v.add("%s: %v", short(t.JobID), err)
			}
		}
	}
}

// auditHistory requires positions for the trip, and every accepted ping in it.
func (s *Sim) auditHistory(ctx context.Context, admin API, jobID string, h Haul, v *verdict) {
	positions, err := admin.History(ctx, jobID)
	if err != nil {
		v.add("%s: %v", short(jobID), err)
		return
	}
	if len(positions) == 0 {
		v.add("%s has no positions", short(jobID))
		return
	}
	stored := map[int64]bool{}
	for _, p := range positions {
		stored[p.PingedAt.UnixMicro()] = true
	}
	missing := 0
	for _, at := range h.Pings {
		if !stored[at.UnixMicro()] {
			missing++
		}
	}
	if missing > 0 {
		v.add("%s is missing %d of %d accepted positions", short(jobID), missing, len(h.Pings))
	}
}

// auditAccess tries things that must be refused. Without auth the services
// refuse nothing, so these are reported as skipped, never as passed.
func (s *Sim) auditAccess(ctx context.Context, jobs []Job) []Check {
	names := []string{checkDriverACL, checkCustList, checkCustJob}
	if !s.authOn {
		out := make([]Check, len(names))
		for i, n := range names {
			out[i] = Check{n, statusSkip, "auth is off: roles and ownership are not enforced"}
		}
		return out
	}
	refused := func(name string, r Request) Check {
		r.Expect = []int{http.StatusForbidden, http.StatusNotFound}
		status, err := s.client.Do(ctx, r)
		if err != nil {
			return Check{name, statusFail, err.Error()}
		}
		return Check{name, statusPass, fmt.Sprintf("got %d", status)}
	}

	driverCheck := Check{checkDriverACL, statusSkip, "no job of this run has a driver"}
	for _, j := range jobs {
		if j.driver() == "" {
			continue
		}
		for _, other := range driverCast {
			if other.ID != j.driver() {
				driverCheck = refused(checkDriverACL, Request{
					Token: other.Token, Method: http.MethodGet, Path: "dispatch/jobs/" + j.ID,
					Route: "GET dispatch/jobs/{id}", Idempotent: true,
				})
				break
			}
		}
		break
	}
	return []Check{
		driverCheck,
		refused(checkCustList, Request{
			Token: tokenCustomer, Method: http.MethodGet, Path: "dispatch/drivers",
			Route: "GET dispatch/drivers", Idempotent: true,
		}),
		// Carries no run label: if it were ever accepted it must not be
		// mistaken for one of the run's hauls.
		refused(checkCustJob, Request{
			Token: tokenCustomer, Method: http.MethodPost, Path: "dispatch/jobs", Route: "POST dispatch/jobs",
			Body: map[string]any{
				"customer_id": customerID, "pickup": "sim-audit-" + s.runID, "dropoff": "must be refused",
				"scheduled_at": s.start,
			},
		}),
	}
}
