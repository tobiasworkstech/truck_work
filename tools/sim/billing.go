package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"
)

const agentBilling = "billing"

func money(v float64) string { return fmt.Sprintf("%.2f", v) }

type bill struct {
	invoiced, amountSet, paid bool
}

// payRun is billing's memory of one payout.
type payRun struct {
	stage  int // 1 the bank was asked to return it, 2 it was reopened
	tapped bool
}

type billing struct {
	s        *Sim
	api      API
	bills    map[string]*bill
	payouts  map[string]*payRun
	disputes map[string]string // job id to the outcome chosen
}

// runBilling is the back office: it prices every finished job, decides the
// drivers' expenses, pays them when the money is there and settles disputes.
// After the dispatcher and the customers are done it keeps trying for a while,
// then leaves the rest to the auditor.
func (s *Sim) runBilling(ctx context.Context, dispatchDone, customersDone <-chan struct{}) {
	b := &billing{s: s, api: API{s.client, tokenAdmin}, bills: map[string]*bill{},
		payouts: map[string]*payRun{}, disputes: map[string]string{}}
	var deadline time.Time
	for {
		if !sleep(ctx, s.wall(time.Minute)) {
			return
		}
		dispatched, hungUp := closed(dispatchDone), closed(customersDone)
		if dispatched && deadline.IsZero() {
			// Late payers, disputes and returns take some simulated minutes.
			deadline = time.Now().Add(s.cfg.AuditWait + s.wall(20*time.Minute))
		}
		open, err := b.round(ctx)
		if err != nil {
			s.fail(ctx, agentBilling, "", err)
		}
		if dispatched && ((err == nil && open == 0 && hungUp) || time.Now().After(deadline)) {
			b.adjust(ctx)
			return
		}
	}
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// round returns how many things are still not settled.
func (b *billing) round(ctx context.Context) (int, error) {
	s := b.s
	jobs, err := s.runJobs(ctx, b.api, "")
	if err != nil {
		return 0, err
	}
	byID := map[string]Job{}
	for _, j := range jobs {
		byID[j.ID] = j
	}
	// Expenses first: an approved one joins the payout that is paid next.
	open := 0
	expenses, err := b.api.Expenses(ctx, "status=submitted", s.since())
	if err != nil {
		return 0, err
	}
	for _, e := range expenses {
		if j, ours := byID[e.JobID]; ours {
			n, _ := s.haulNumber(j)
			open++
			b.decide(ctx, n, e)
		}
	}
	if err := b.settleDisputes(ctx, byID); err != nil {
		return 0, err
	}
	invoices, err := b.api.Invoices(ctx, s.since())
	if err != nil {
		return 0, err
	}
	payouts, err := b.api.Payouts(ctx, s.since())
	if err != nil {
		return 0, err
	}
	approved, err := b.api.Expenses(ctx, "status=approved", s.since())
	if err != nil {
		return 0, err
	}
	for _, e := range approved {
		if _, ours := byID[e.JobID]; ours && e.PayoutID == nil {
			open++ // waits for the job's payout
		}
	}
	for _, j := range jobs {
		n, _ := s.haulNumber(j)
		bl := b.bills[j.ID]
		if bl == nil {
			bl = &bill{}
			b.bills[j.ID] = bl
		}
		if j.Status == stCompleted {
			if !b.invoice(ctx, n, j, bl, invoices) {
				open++
			}
			bl.paid = false
		}
		for _, p := range payouts {
			if p.JobID == nil || *p.JobID != j.ID {
				continue
			}
			jobPayout := p.Kind != "expenses"
			if jobPayout && j.Status != stCompleted {
				continue
			}
			if !b.payout(ctx, n, j.ID, p) {
				open++
			} else if jobPayout {
				bl.paid = true
			}
		}
		if j.Status == stCompleted && !bl.paid {
			open++
		}
	}
	return open, nil
}

func (b *billing) decide(ctx context.Context, n int, e Expense) {
	s := b.s
	approve := s.pol.Billing.ApproveExpense(deriveRNG(s.cfg.Seed, "billing", "expense", n), n)
	s.rec.Decision(n, "expense approve=%t", approve)
	verb, body := "reject", map[string]string{"note": "no receipt for this"}
	if approve {
		verb, body = "approve", map[string]string{}
		if e.HasReceipt {
			if _, err := b.api.status(ctx, http.MethodGet, "payouts/expenses/"+e.ID+"/receipt", "payouts/expenses/{id}/receipt", nil); err != nil {
				s.fail(ctx, agentBilling, e.JobID, err)
			}
		}
	}
	status, err := b.api.post(ctx, "payouts/expenses/"+e.ID+"/"+verb, "payouts/expenses/{id}/"+verb, body, nil, true,
		http.StatusOK, http.StatusConflict)
	if err != nil {
		s.fail(ctx, agentBilling, e.JobID, err)
		return
	}
	if status == http.StatusConflict {
		// The driver's payout has been sent: the claim is turned down instead.
		if _, err := b.api.post(ctx, "payouts/expenses/"+e.ID+"/reject", "payouts/expenses/{id}/reject",
			map[string]string{"note": "the payout has been sent"}, nil, true); err != nil {
			s.fail(ctx, agentBilling, e.JobID, err)
			return
		}
		approve = false
		s.rec.Update(n, func(h *Haul) { h.Unclaimed++ })
	}
	s.rec.Update(n, func(h *Haul) {
		if h.Expenses == nil {
			h.Expenses = map[string]bool{}
		}
		h.Expenses[e.ID] = approve
	})
	verb = "approve"
	if !approve {
		verb = "reject"
	}
	s.act(agentBilling, verb+"_expense", e.JobID, money(float64(e.AmountCents)/100))
	s.rec.Did("expense_" + map[bool]string{true: "approved", false: "rejected"}[approve])
}

// invoice prices a completed job's invoice and reports whether that is done,
// and, when payments are on, the customer has paid it.
func (b *billing) invoice(ctx context.Context, n int, j Job, bl *bill, invoices []Invoice) bool {
	s := b.s
	i := slices.IndexFunc(invoices, func(i Invoice) bool { return i.JobID != nil && *i.JobID == j.ID })
	if i < 0 {
		return false
	}
	inv := invoices[i]
	amount, _ := s.pol.Billing.Amounts(deriveRNG(s.cfg.Seed, "billing", n))
	if !bl.amountSet {
		if s.pol.Billing.AddWaiting(deriveRNG(s.cfg.Seed, "billing", "waiting", n), n) && inv.DetentionSuggestedCents != nil {
			amount = float64(toCents(amount)+*inv.DetentionSuggestedCents) / 100
		}
		if !b.price(ctx, n, j.ID, inv.ID, amount) {
			return false
		}
		bl.amountSet = true
		s.rec.Decision(n, "invoice %s", money(amount))
		b.observeMode(ctx, inv.ID)
		return false
	}
	switch {
	case s.mode == "":
		b.observeMode(ctx, inv.ID)
		return false
	case s.mode == paySim:
		return inv.Status == "paid"
	}
	return true
}

func (b *billing) price(ctx context.Context, n int, jobID, invoiceID string, amount float64) bool {
	s := b.s
	// 409: held by a dispute, or already being paid.
	status, err := b.api.c.Do(ctx, Request{
		Token: b.api.token, Method: http.MethodPut, Path: "invoices/invoices/" + invoiceID, Route: "PUT invoices/invoices/{id}",
		Body: map[string]float64{"amount": amount}, Idempotent: true, Expect: []int{http.StatusOK, http.StatusConflict},
	})
	if err != nil {
		s.fail(ctx, agentBilling, jobID, err)
		return false
	}
	if status != http.StatusOK {
		return false
	}
	s.rec.Update(n, func(h *Haul) { h.Priced, h.InvoiceAmount = true, amount })
	s.act(agentBilling, "price_invoice", jobID, money(amount))
	return true
}

// observeMode learns from a priced invoice whether the stack takes payment:
// with payments off it is never payable.
func (b *billing) observeMode(ctx context.Context, invoiceID string) {
	s := b.s
	if s.mode != "" {
		return
	}
	inv, err := b.api.Invoice(ctx, invoiceID)
	if err != nil {
		s.fail(ctx, agentBilling, "", err)
		return
	}
	switch {
	case inv.Payable || inv.Payment != nil:
		s.mode = paySim
	case inv.Status == "pending" && !inv.OnHold && inv.Amount > 0:
		s.mode = payNone
	default:
		return
	}
	s.log("billing", "payments", "", "mode "+s.mode)
}

// payout prices and pays one payout and reports whether it is paid.
func (b *billing) payout(ctx context.Context, n int, jobID string, p Payout) bool {
	s := b.s
	run := b.payouts[p.ID]
	if run == nil {
		run = &payRun{}
		b.payouts[p.ID] = run
	}
	plan := s.pol.Billing.Payout(deriveRNG(s.cfg.Seed, "billing", "payout", n), n)
	isJob := p.Kind != "expenses"
	switch p.Status {
	case "paid":
		if s.mode == paySim && plan.Return && isJob && run.stage == 0 {
			if err := s.forceReturn(ctx, "payout", p.ID); err != nil {
				s.fail(ctx, agentBilling, jobID, err)
				return false
			}
			run.stage = 1
			return false
		}
		return run.stage != 1
	case "processing":
		return false
	case "payment_returned":
		if _, err := b.api.post(ctx, "payouts/payouts/"+p.ID+"/reopen", "payouts/payouts/{id}/reopen", nil, nil, false); err != nil {
			s.fail(ctx, agentBilling, jobID, err)
			return false
		}
		run.stage = 2
		s.act(agentBilling, "reopen_payout", jobID, "the bank returned it")
		s.rec.Did("payment_returned")
		return false
	}
	_, amount := s.pol.Billing.Amounts(deriveRNG(s.cfg.Seed, "billing", n))
	if isJob && !sameMoney(p.Amount, amount) {
		if err := b.api.put(ctx, "payouts/payouts/"+p.ID, "payouts/payouts/{id}", map[string]float64{"amount": amount}, &p); err != nil {
			s.fail(ctx, agentBilling, jobID, err)
			return false
		}
		s.rec.Decision(n, "payout %s", money(amount))
		s.rec.Update(n, func(h *Haul) { h.PayoutAmount = amount })
		s.act(agentBilling, "price_payout", jobID, money(amount))
	}
	// The total moves when an expense joins: read it again before confirming it.
	if err := b.api.get(ctx, "payouts/payouts/"+p.ID, "payouts/payouts/{id}", &p); err != nil {
		s.fail(ctx, agentBilling, jobID, err)
		return false
	}
	if s.mode == "" {
		return false // learned from the first priced invoice
	}
	if s.mode == paySim && !b.covered(ctx, p.total()) {
		s.rec.Action(agentBilling, "held_back")
		return false
	}
	s.bankMu.Lock()
	defer s.bankMu.Unlock()
	pay := func() (int, error) {
		return b.api.post(ctx, "payouts/payouts/"+p.ID+"/pay", "payouts/payouts/{id}/pay",
			map[string]int64{"expected_amount_cents": p.total()}, nil, false,
			http.StatusOK, http.StatusAccepted, http.StatusConflict)
	}
	status, err := pay()
	if err != nil {
		s.fail(ctx, agentBilling, jobID, err)
		return false
	}
	if status == http.StatusConflict {
		return false // not completed yet, reassigned or the total changed
	}
	s.act(agentBilling, "pay_payout", jobID, money(float64(p.total())/100))
	if status == http.StatusAccepted && plan.DoubleTap && !run.tapped {
		run.tapped = true
		again, err := pay()
		if err != nil {
			s.fail(ctx, agentBilling, jobID, err)
		} else if again == http.StatusAccepted {
			s.rec.Update(n, func(h *Haul) { h.DoublePaid = true })
		}
	}
	// A payment under way is seen settled in a later round.
	return status == http.StatusOK && s.mode == payNone
}

// covered reports whether the company account can pay cents now.
func (b *billing) covered(ctx context.Context, cents int64) bool {
	s := b.s
	company, found, err := s.bank.Company(ctx)
	if err != nil {
		s.fail(ctx, agentBilling, "", err)
		return false
	}
	return !found || company.Available >= cents
}

// settleDisputes resolves a dispute once the customer has seen its effect, and
// changes the amount afterwards when the outcome says so.
func (b *billing) settleDisputes(ctx context.Context, run map[string]Job) error {
	s := b.s
	tickets, err := listAll[Ticket](ctx, b.api, "tickets/tickets?review_status=disputed", "tickets/tickets", "tickets", nil)
	if err != nil {
		return err
	}
	for _, t := range tickets {
		j, ours := run[t.JobID]
		if !ours || t.ReviewStatus != "disputed" || !s.radio.raised("held-tried "+t.JobID) {
			continue
		}
		n, _ := s.haulNumber(j)
		outcome := s.pol.Billing.Outcome(deriveRNG(s.cfg.Seed, "billing", "outcome", n), n)
		if _, err := b.api.post(ctx, "tickets/tickets/"+t.ID+"/resolve", "tickets/tickets/{id}/resolve",
			map[string]string{"note": "checked the photos", "outcome": outcome}, nil, false); err != nil {
			s.fail(ctx, agentBilling, t.JobID, err)
			continue
		}
		b.disputes[t.JobID] = outcome
		s.rec.Decision(n, "dispute %s", outcome)
		s.rec.Update(n, func(h *Haul) { h.Outcome = outcome })
		s.act(agentBilling, "resolve_dispute", t.JobID, outcome)
		s.rec.Did("dispute_resolved")
	}
	// An adjusted outcome lowers the invoice once the hold is gone.
	for jobID, outcome := range b.disputes {
		if outcome != "adjusted" {
			continue
		}
		invoices, err := b.api.Invoices(ctx, s.since())
		if err != nil {
			return err
		}
		for _, inv := range invoices {
			if inv.JobID == nil || *inv.JobID != jobID || inv.OnHold {
				continue
			}
			if inv.Status != "pending" {
				delete(b.disputes, jobID) // paid or on its way: nothing to change
				continue
			}
			n, _ := s.haulNumber(run[jobID])
			if b.price(ctx, n, jobID, inv.ID, float64(toCents(inv.Amount)*9/10)/100) {
				delete(b.disputes, jobID)
			}
		}
	}
	return nil
}

// adjust records a correction on one driver's statement. It is never paid.
func (b *billing) adjust(ctx context.Context) {
	s := b.s
	cents := s.pol.Billing.Adjustment(deriveRNG(s.cfg.Seed, "billing", "adjustment"))
	if cents == 0 {
		return
	}
	driver := driverCast[0].ID
	var out struct {
		ID string `json:"id"`
	}
	if _, err := b.api.post(ctx, "payouts/settlement-adjustments", "payouts/settlement-adjustments", map[string]any{
		"driver_id": driver, "amount_cents": cents, "reason": "sim-" + s.runID + " tool allowance",
		"date": time.Now().UTC().Format(time.DateOnly),
	}, &out, false); err != nil {
		s.fail(ctx, agentBilling, "", err)
		return
	}
	s.rec.Run(func(rr *RunRecord) { rr.Adjustments[out.ID] = driver })
	s.act(agentBilling, "adjustment", out.ID, money(float64(cents)/100))
	s.rec.Did("adjustment")
}
