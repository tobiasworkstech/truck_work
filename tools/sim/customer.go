package main

import (
	"context"
	"net/http"
	"time"
)

// call is the customer phoning the dispatcher; only staff may create jobs.
type call struct {
	req      HaulRequest
	customer string
	reply    chan string // job or order id, or "" when it could not be booked
}

// request is one line of the plan.
type request struct {
	Ask
	haul HaulRequest
	at   time.Duration // simulated time after the start
}

type followed struct {
	n       int
	status  string
	tracked bool
	ticket  bool
	invoice bool

	// after completion
	done      bool // nothing left to do about this job
	review    string
	reviewed  bool // confirmed, or disputed and resolved
	disputed  bool // the dispute is open
	paySince  time.Time
	tried     bool // a payment was started
	returning int  // 1 asked the bank to return, 2 the record shows it
}

type customer struct {
	s    *Sim
	me   customerIdentity
	api  API
	jobs map[string]*followed
	want map[int]bool // job numbers still expected
}

const agentCustomer = "customer"

func (s *Sim) runCustomer(ctx context.Context, me customerIdentity, requests []request, start time.Time) {
	c := &customer{s: s, me: me, api: API{s.client, me.Token}, jobs: map[string]*followed{}, want: map[int]bool{}}
	for _, r := range requests {
		for n := r.haul.N; n < r.haul.N+r.haul.Loads; n++ {
			c.want[n] = true
		}
	}
	every := s.wall(time.Minute)
	for _, r := range requests {
		for next := start.Add(time.Duration(float64(r.at) / s.cfg.Speed)); time.Until(next) > 0; {
			if !sleep(ctx, min(every, time.Until(next))) {
				return
			}
			c.follow(ctx)
		}
		c.ask(ctx, r)
		if ctx.Err() != nil {
			return
		}
	}
	for !c.satisfied() {
		if !sleep(ctx, every) {
			return
		}
		c.follow(ctx)
	}
}

func (c *customer) ask(ctx context.Context, r request) {
	s := c.s
	n := r.haul.N
	for k := n; k < n+r.haul.Loads; k++ {
		s.rec.Update(k, func(h *Haul) { h.CustomerID = c.me.ID })
	}
	s.rec.Decision(n, "haul %s to %s", r.haul.Pickup.Name, r.haul.Dropoff.Name)
	s.rec.Decision(n, "ask %s loads=%d extra=%q", r.Via, r.haul.Loads, r.Extra)
	if r.Extra != "" {
		c.extra(ctx, r)
	}
	// A customer who could not be served tries twice more.
	for range maxCalls {
		var ok bool
		if r.Via == viaBooking {
			ok = c.bookOnline(ctx, r)
		} else {
			ok = c.phone(ctx, r)
		}
		if ok || !sleep(ctx, s.wall(time.Minute)) {
			return
		}
	}
	s.radio.abandon(n, r.haul.Loads)
}

func (c *customer) phone(ctx context.Context, r request) bool {
	s := c.s
	s.act(agentCustomer, "call", "", r.haul.Pickup.Name+" to "+r.haul.Dropoff.Name)
	cl := call{req: r.haul, customer: c.me.ID, reply: make(chan string, 1)}
	select {
	case s.phone <- cl:
	case <-ctx.Done():
		return true
	}
	select {
	case id := <-cl.reply:
		if id == "" {
			return false
		}
		if r.Via == viaPhone {
			c.jobs[id] = &followed{n: r.haul.N}
			s.rec.Did("phone_booking")
		}
		return true
	case <-ctx.Done():
		return true
	}
}

// booking sends a booking request. The label tells the dispatcher what it is.
func (c *customer) booking(ctx context.Context, pickup string, haul HaulRequest) (Booking, error) {
	var b Booking
	_, err := c.api.post(ctx, "dispatch/booking-requests", "dispatch/booking-requests", map[string]any{
		"customer_id": c.me.ID, // ignored when auth is on
		"pickup":      pickup, "pickup_lat": haul.Pickup.Lat, "pickup_lng": haul.Pickup.Lng,
		"dropoff": haul.Dropoff.Name, "dropoff_lat": haul.Dropoff.Lat, "dropoff_lng": haul.Dropoff.Lng,
		"material": "gravel", "requested_for": time.Now().UTC(),
	}, &b, false)
	return b, err
}

func (c *customer) bookOnline(ctx context.Context, r request) bool {
	s := c.s
	b, err := c.booking(ctx, s.label(r.haul.N, r.haul.Pickup.Name), r.haul)
	if err != nil {
		s.fail(ctx, agentCustomer, "", err)
		return false
	}
	s.rec.Update(r.haul.N, func(h *Haul) { h.BookingID = b.ID })
	s.act(agentCustomer, "request_haul", "", r.haul.Pickup.Name+" to "+r.haul.Dropoff.Name)
	return true
}

// extra is a request that must not become a job: one the dispatcher declines,
// or one the customer withdraws.
func (c *customer) extra(ctx context.Context, r request) {
	s := c.s
	b, err := c.booking(ctx, s.extraLabel(r.Extra, r.haul.N), r.haul)
	if err != nil {
		s.fail(ctx, agentCustomer, "", err)
		return
	}
	if r.Extra == extraWithdrawn {
		if _, err := c.api.post(ctx, "dispatch/booking-requests/"+b.ID+"/withdraw", "dispatch/booking-requests/{id}/withdraw", nil, nil, false); err != nil {
			// With auth off the dispatcher is as much the customer as we are.
			s.fail(ctx, agentCustomer, "", err)
			return
		}
		s.act(agentCustomer, "withdraw", "", "")
		s.rec.Did("booking_withdrawn")
	}
	s.rec.Run(func(rr *RunRecord) { rr.Extras[b.ID] = r.Extra })
}

func (c *customer) satisfied() bool {
	for _, n := range c.s.radio.gaveUp() {
		delete(c.want, n)
	}
	seen := map[int]bool{}
	for _, f := range c.jobs {
		if f.status != stCancelled && !f.done {
			return false
		}
		seen[f.n] = true
	}
	for n := range c.want {
		if !seen[n] {
			return false
		}
	}
	return true
}

// follow is the customer looking at the portal.
func (c *customer) follow(ctx context.Context) {
	s := c.s
	if len(c.want) == 0 {
		return
	}
	jobs, err := s.runJobs(ctx, c.api, "")
	if err != nil {
		s.fail(ctx, agentCustomer, "", err)
		return
	}
	var completed []Job
	for _, j := range jobs {
		n, _ := s.haulNumber(j)
		if j.CustomerID != c.me.ID || !c.want[n] { // with auth off the list has everybody's
			continue
		}
		f := c.jobs[j.ID]
		if f == nil {
			f = &followed{n: n}
			c.jobs[j.ID] = f
		}
		if f.status != j.Status {
			// Detail view on every change of status.
			if _, err := c.api.Job(ctx, j.ID); err != nil {
				s.fail(ctx, agentCustomer, j.ID, err)
				continue
			}
			f.status = j.Status
			s.rec.Action(agentCustomer, "status_seen")
			s.debug(agentCustomer, "sees", j.ID, j.Status)
		}
		if !f.tracked && (j.Status == stEnRoute || j.Status == stOnSite || j.Status == stEnRouteDropoff || j.Status == stCompleted) {
			// 404 until tracking-svc has consumed the job event.
			positions, err := c.api.History(ctx, j.ID, 404)
			if err != nil {
				s.fail(ctx, agentCustomer, j.ID, err)
			} else if len(positions) > 0 {
				f.tracked = true
				s.act(agentCustomer, "tracked", j.ID, "truck on the map")
			}
		}
		if j.Status == stCompleted && !f.done {
			if !f.ticket {
				c.readTicket(ctx, j.ID, f)
			}
			completed = append(completed, j)
		}
	}
	if len(completed) == 0 {
		return
	}
	invoices, err := c.api.Invoices(ctx, s.since())
	if err != nil {
		s.fail(ctx, agentCustomer, "", err)
		return
	}
	for _, inv := range invoices {
		if inv.JobID == nil || inv.Amount <= 0 {
			continue
		}
		if f := c.jobs[*inv.JobID]; f != nil && f.status == stCompleted && !f.done && f.ticket {
			c.settle(ctx, *inv.JobID, inv, f)
		}
	}
}

func (c *customer) ticketOf(ctx context.Context, jobID string) (Ticket, bool) {
	tickets, err := c.api.JobTickets(ctx, jobID)
	if err != nil {
		c.s.fail(ctx, agentCustomer, jobID, err)
		return Ticket{}, false
	}
	for _, t := range tickets {
		if t.JobID == jobID {
			return t, true
		}
	}
	return Ticket{}, false
}

func (c *customer) readTicket(ctx context.Context, jobID string, f *followed) {
	s := c.s
	t, ok := c.ticketOf(ctx, jobID)
	if !ok {
		return
	}
	if _, _, err := c.api.Ticket(ctx, t.ID); err != nil {
		s.fail(ctx, agentCustomer, jobID, err)
		return
	}
	f.ticket = true
	s.act(agentCustomer, "read_ticket", jobID, "")
}

// settle is what the customer does about a finished, priced job: read the
// invoice, confirm or dispute the ticket, and pay when payments are on.
func (c *customer) settle(ctx context.Context, jobID string, inv Invoice, f *followed) {
	s := c.s
	if !f.invoice {
		if _, err := c.api.Invoice(ctx, inv.ID); err != nil {
			s.fail(ctx, agentCustomer, jobID, err)
			return
		}
		f.invoice = true
		s.act(agentCustomer, "read_invoice", jobID, money(inv.Amount))
		f.review = s.pol.Customer.Review(deriveRNG(s.cfg.Seed, "customer", "review", f.n), f.n)
		s.rec.Decision(f.n, "review %q", f.review)
	}
	if !f.reviewed {
		c.review(ctx, jobID, inv, f)
		return
	}
	c.pay(ctx, jobID, inv, f)
}

func (c *customer) review(ctx context.Context, jobID string, inv Invoice, f *followed) {
	s := c.s
	if f.review == reviewNone {
		f.reviewed = true
		return
	}
	t, ok := c.ticketOf(ctx, jobID)
	if !ok {
		return
	}
	act := func(verb string, body any) bool {
		status, err := c.api.post(ctx, "tickets/tickets/"+t.ID+"/"+verb, "tickets/tickets/{id}/"+verb, body, nil, true,
			http.StatusOK, http.StatusConflict)
		if err != nil {
			s.fail(ctx, agentCustomer, jobID, err)
		}
		if err == nil && status == http.StatusConflict {
			f.reviewed = true // the ticket was never closed; nothing to review
		}
		return err == nil && status == http.StatusOK
	}
	switch {
	case f.review == reviewConfirm:
		if act("confirm", nil) {
			f.reviewed = true
			s.rec.Update(f.n, func(h *Haul) { h.Review = reviewConfirm })
			s.act(agentCustomer, "confirm_ticket", jobID, "")
			s.rec.Did("ticket_confirmed")
		}
	case !f.disputed:
		if act("dispute", map[string]string{"reason": "the load was short"}) {
			f.disputed = true
			s.rec.Update(f.n, func(h *Haul) { h.Review = reviewDispute })
			s.act(agentCustomer, "dispute_ticket", jobID, "")
			s.rec.Did("ticket_disputed")
		}
	case !s.radio.raised("held-tried " + jobID):
		// The hold reaches the invoice through an event.
		now, err := c.api.Invoice(ctx, inv.ID)
		if err != nil {
			s.fail(ctx, agentCustomer, jobID, err)
			return
		}
		if now.Status == "processing" || now.Status == "paid" {
			s.radio.raise("held-tried " + jobID) // too late to hold, as intended
			return
		}
		if !now.OnHold {
			return
		}
		s.rec.Update(f.n, func(h *Haul) { h.HeldSeen = true })
		status, err := c.api.status(ctx, http.MethodPost, "invoices/invoices/"+inv.ID+"/pay", "invoices/invoices/{id}/pay", nil)
		if err != nil {
			s.fail(ctx, agentCustomer, jobID, err)
			return
		}
		if status == http.StatusOK || status == http.StatusAccepted {
			s.rec.Update(f.n, func(h *Haul) { h.HeldPaid = true })
		}
		s.radio.raise("held-tried " + jobID)
	default:
		now, _, err := c.api.Ticket(ctx, t.ID)
		if err != nil {
			s.fail(ctx, agentCustomer, jobID, err)
		} else if now.ReviewStatus == "resolved" {
			f.reviewed = true
			s.act(agentCustomer, "sees_resolution", jobID, now.ResolvedOutcome)
		}
	}
}

// pay follows the invoice to paid. With payments off the invoice is never
// payable and reading it was all there is to do.
func (c *customer) pay(ctx context.Context, jobID string, inv Invoice, f *followed) {
	s := c.s
	plan := s.pol.Customer.Pay(deriveRNG(s.cfg.Seed, "customer", "pay", f.n), f.n)
	if inv.Payment == nil && !inv.Payable {
		// Off, unless a hold or a pending change is in the way.
		if inv.Status == "pending" && !inv.OnHold {
			f.done = true
		}
		return
	}
	if inv.Payment != nil && !inv.Payment.Simulated {
		s.log(agentCustomer, "error", jobID, "a payment is not marked simulated; not paying")
		return
	}
	switch {
	case f.returning == 1 && inv.Status == "payment_returned":
		f.returning, f.tried = 2, false
		f.paySince = time.Time{}
		s.act(agentCustomer, "sees_return", jobID, "paying again")
		s.rec.Did("payment_returned")
	case f.returning == 1 || inv.Status == "processing":
		return
	case inv.Status == "paid":
		if plan.Return && f.returning == 0 {
			if err := s.forceReturn(ctx, "invoice", inv.ID); err != nil {
				s.fail(ctx, agentCustomer, jobID, err)
				return
			}
			f.returning = 1
			return
		}
		f.done = true
		s.act(agentCustomer, "paid", jobID, money(inv.Amount))
		return
	}
	if !inv.Payable {
		return
	}
	if f.paySince.IsZero() {
		f.paySince = time.Now()
		s.rec.Decision(f.n, "pay after %s unfunded=%t double=%t return=%t",
			plan.Delay.Round(time.Second), plan.Unfunded, plan.DoubleTap, plan.Return)
	}
	if !f.tried && time.Since(f.paySince) < s.wall(plan.Delay) {
		return
	}
	if inv.Payment != nil && inv.Payment.State == "failed" {
		s.rec.Action(agentCustomer, "payment_failed")
		s.rec.Did("unfunded_retry")
	}
	c.startPayment(ctx, jobID, inv, f, plan)
}

func (c *customer) startPayment(ctx context.Context, jobID string, inv Invoice, f *followed, plan PayPlan) {
	s := c.s
	s.bankMu.Lock()
	defer s.bankMu.Unlock()
	if plan.Unfunded && !f.tried && f.returning == 0 {
		if err := s.bank.failNext(ctx); err != nil {
			s.fail(ctx, agentCustomer, jobID, err)
		}
	}
	// The amount shown is the amount confirmed: a stale one is refused.
	post := func() (int, error) {
		return c.api.post(ctx, "invoices/invoices/"+inv.ID+"/pay", "invoices/invoices/{id}/pay",
			map[string]int64{"expected_amount_cents": toCents(inv.Amount)}, nil, false,
			http.StatusOK, http.StatusAccepted, http.StatusConflict)
	}
	status, err := post()
	if err != nil {
		s.fail(ctx, agentCustomer, jobID, err)
		return
	}
	if status == http.StatusConflict {
		return // changed, held or already paid: read it again
	}
	f.tried = true
	s.act(agentCustomer, "pay", jobID, money(inv.Amount)+" (simulated)")
	s.rec.Did("pay_invoice")
	if plan.Delay >= 10*time.Minute {
		s.rec.Did("paid_late")
	}
	if !plan.DoubleTap {
		return
	}
	again, err := post()
	if err != nil {
		s.fail(ctx, agentCustomer, jobID, err)
		return
	}
	// A second tap on a payment under way answers 200. It may start a new one
	// only if the first had already failed, which the auditor's ledger shows.
	now, err := c.api.Invoice(ctx, inv.ID)
	if err == nil && again == http.StatusAccepted && now.Status == "processing" && !(plan.Unfunded && f.returning == 0) {
		s.rec.Update(f.n, func(h *Haul) { h.DoublePaid = true })
	}
	s.act(agentCustomer, "double_tap", jobID, "pay again")
	s.rec.Did("double_tap_pay")
}
