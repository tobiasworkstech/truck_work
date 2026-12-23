// Every audit check must be able to fail: a full day runs against the fake
// platform, one fault is planted at a time, and the check for it has to see it.
package main

import (
	"context"
	"io"
	"slices"
	"testing"
	"time"
)

// set changes a value and returns how to undo it.
func set[T any](p *T, v T) func() {
	old := *p
	*p = v
	return func() { *p = old }
}

// haulWith returns the first haul that fits.
func haulWith(t *testing.T, s *Sim, ok func(Haul) bool) Haul {
	t.Helper()
	for _, h := range s.rec.Hauls() {
		if ok(h) {
			return h
		}
	}
	t.Fatal("the day has no haul to plant this fault on")
	return Haul{}
}

// haul changes the record of a haul and returns how to undo it.
func haul(s *Sim, n int, change func(*Haul)) func() {
	var old Haul
	s.rec.Update(n, func(h *Haul) { old = *h; change(h) })
	return func() { s.rec.Update(n, func(h *Haul) { *h = old }) }
}

func TestEveryAuditCheckCanFail(t *testing.T) {
	f, url := newFake(t)
	f.payments = true
	cfg := fulldayConfig(url, paySim)
	s := New(cfg, io.Discard)
	report, err := s.Run(context.Background())
	if err != nil || !report.Passed {
		t.Fatalf("the day failed: %v %+v", err, report)
	}
	ctx := context.Background()
	baseline := s.auditOnce(ctx)
	if bad := failed(baseline); len(bad) > 0 {
		t.Fatalf("not in order before any fault: %+v", baseline)
	}

	completed := func(h Haul) bool { return f.job(h.JobID) != nil && f.job(h.JobID).Status == stCompleted }
	done := haulWith(t, s, completed)
	doneJob := f.job(done.JobID)
	cancelled := haulWith(t, s, func(h Haul) bool { return h.CancelReason != "" && f.job(h.JobID) != nil })
	expired := haulWith(t, s, func(h Haul) bool { return h.Expired })
	confirmed := haulWith(t, s, func(h Haul) bool { return h.Review == reviewConfirm })
	reassigned := haulWith(t, s, func(h Haul) bool {
		return len(h.OldDrivers) > 0 && h.OldDrivers[0] != f.job(h.JobID).driver()
	})
	rejected := haulWith(t, s, func(h Haul) bool { return len(h.Rejections) > 0 })
	messaged := haulWith(t, s, func(h Haul) bool { return len(h.Messages) > 0 })
	ff, run := &f.features, s.rec.RunRecord()

	company := func() *BankAccount { return f.bank.accounts["company"] }
	settledAttempt := func(id string) *Attempt {
		for _, a := range ff.attempts[id] {
			if a.State == "settled" {
				return a
			}
		}
		t.Fatal("no settled attempt")
		return nil
	}
	eventsWithout := func(jobID string, drop func(*TimelineEvent)) func() {
		changed := slices.Clone(f.events[jobID])
		for i := range changed {
			drop(&changed[i])
		}
		old := f.events[jobID]
		f.events[jobID] = changed
		return func() { f.events[jobID] = old }
	}
	approvedExpense := func() *fakeExpense {
		return find(ff.expenses, func(e *fakeExpense) bool { return e.Status == "approved" })
	}

	faults := []struct {
		name, check string
		plant       func() func()
	}{
		{"two jobs for a request", checkBooked, func() func() {
			twin := *doneJob
			twin.ID = f.newID()
			return set(&f.jobs, append(slices.Clone(f.jobs), &twin))
		}},
		{"a job left pending", checkTerminal, func() func() { return set(&doneJob.Status, stPending) }},
		{"a second ticket", checkTickets, func() func() {
			return set(&f.tickets, append(slices.Clone(f.tickets), &Ticket{ID: f.newID(), JobID: done.JobID, CreatedAt: time.Now()}))
		}},
		{"a wrong invoice amount", checkMoney, func() func() { return set(&f.invoiceFor(done.JobID).Amount, 1) }},
		{"paid to another driver", checkMoney, func() func() {
			p := f.payoutFor(done.JobID, doneJob.driver(), "job")
			return set(&p.DriverID, otherDriver(p.DriverID).ID)
		}},
		{"a billed cancelled job", checkCancelled, func() func() {
			id := cancelled.JobID
			return set(&f.invoices, append(slices.Clone(f.invoices),
				&Invoice{ID: f.newID(), JobID: &id, CustomerID: &doneJob.CustomerID, CreatedAt: time.Now()}))
		}},
		{"lost positions", checkHistory, func() func() { return set(&f.pings, nil) }},
		{"the customer's invoice is someone else's", checkCustomer, func() func() {
			other := "nobody"
			return set(&f.invoiceFor(done.JobID).CustomerID, &other)
		}},
		{"a driver reads any job", checkDriverACL, func() func() { return set(&f.leakToDriver, true) }},
		{"a customer lists drivers", checkCustList, func() func() { return asStaff(f, tokenCustomer) }},
		{"a customer creates jobs", checkCustJob, func() func() {
			jobs := slices.Clone(f.jobs)
			undo := asStaff(f, tokenCustomer)
			return func() { undo(); f.jobs = jobs }
		}},
		{"completed twice", checkOnce, func() func() {
			old := f.events[done.JobID]
			f.events[done.JobID] = append(slices.Clone(old), TimelineEvent{From: stCompleted, To: stCompleted})
			return func() { f.events[done.JobID] = old }
		}},
		{"a ticket closed again", checkRetap, func() func() {
			return haul(s, done.N, func(h *Haul) { h.TicketRetaps, h.TicketRetapAccepted = 1, true })
		}},
		{"internal photo links", checkPhotos, func() func() { return set(&f.absoluteURLs, true) }},
		{"a rejected job stays", checkRejCancel, func() func() {
			return haul(s, done.N, func(h *Haul) { h.RejectedCancelRefused = true })
		}},
		{"the wrong payment mode", checkMode, func() func() { return set(&s.cfg.Payments, payNone) }},
		{"a request without its job", checkBookings, func() func() {
			h := haulWith(t, s, func(h Haul) bool { return h.BookingID != "" })
			b := find(ff.bookings, func(b *fakeBooking) bool { return b.ID == h.BookingID })
			return set(&b.JobID, nil)
		}},
		{"a declined request approved", checkBookings, func() func() {
			for id := range run.Extras {
				return set(&find(ff.bookings, func(b *fakeBooking) bool { return b.ID == id }).Status, "approved")
			}
			t.Fatal("no extra request")
			return nil
		}},
		{"a rejection without a reason", checkReasons, func() func() {
			return eventsWithout(rejected.JobID, func(e *TimelineEvent) { e.Reason = "" })
		}},
		{"no expiry on the timeline", checkExpiry, func() func() {
			return eventsWithout(expired.JobID, func(e *TimelineEvent) { e.ActorRole = "staff" })
		}},
		{"a late accept", checkExpiry, func() func() {
			return haul(s, expired.N, func(h *Haul) { h.LateAccepted = true })
		}},
		{"an expense on no payout", checkPayouts, func() func() { return set(&approvedExpense().PayoutID, nil) }},
		{"an expense paid twice", checkPayouts, func() func() {
			e := approvedExpense()
			p := find(f.payouts, func(p *Payout) bool { return p.ID == *e.PayoutID })
			return set(&p.ExpensesCents, p.ExpensesCents+e.AmountCents)
		}},
		{"an expense never decided", checkPayouts, func() func() { return set(&approvedExpense().Status, "submitted") }},
		{"a confirmation lost", checkReview, func() func() {
			return set(&f.ticketFor(confirmed.JobID).ReviewStatus, "none")
		}},
		{"a hold left behind", checkReview, func() func() {
			return set(&f.invoiceFor(confirmed.JobID).OnHold, true)
		}},
		{"a held invoice paid", checkReview, func() func() {
			return haul(s, confirmed.N, func(h *Haul) { h.HeldPaid = true })
		}},
		{"the old driver still reads", checkReassigned, func() func() { return set(&f.leakToDriver, true) }},
		{"a message disappears", checkMessages, func() func() {
			return set(&ff.messages, slices.DeleteFunc(slices.Clone(ff.messages), func(m *fakeMessage) bool { return m.ID == messaged.Messages[0] }))
		}},
		{"old messages shown to the next driver", checkMessages, func() func() {
			old := ff.since[reassigned.JobID]
			ff.since[reassigned.JobID] = 0
			return func() { ff.since[reassigned.JobID] = old }
		}},
		{"customers see what staff see", checkPrivacy, func() func() {
			jobs := slices.Clone(f.jobs)
			undo := asStaff(f, tokenCustomer)
			return func() { undo(); f.jobs = jobs }
		}},
		{"a problem left open", checkIncidents, func() func() { return set(&ff.incidents[0].Status, "open") }},
		{"a problem recorded twice", checkIncidents, func() func() {
			twin := *ff.incidents[0]
			twin.ID = f.newID()
			return set(&ff.incidents, append(slices.Clone(ff.incidents), &twin))
		}},
		{"an order that counts wrong", checkOrders, func() func() { return set(&f.miscount, true) }},
		{"a truck left in maintenance", checkTrucks, func() func() {
			for id := range run.Unsafe {
				if run.Unsafe[id] {
					return set(&find(ff.trucks, func(t *Truck) bool { return t.ID == id }).Status, "maintenance")
				}
			}
			t.Fatal("no unsafe truck")
			return nil
		}},
		{"a wrong waiting charge", checkWaiting, func() func() {
			wrong := int64(99999)
			return set(&f.invoiceFor(done.JobID).DetentionSuggestedCents, &wrong)
		}},
		{"an adjustment missing", checkSettlement, func() func() { return set(&ff.adjustments, nil) }},
		{"an unbalanced ledger", checkLedger, func() func() {
			old := f.bank.entries["fees"]
			f.bank.entries["fees"] = append(slices.Clone(old), Entry{Amount: 1, At: time.Now()})
			return func() { f.bank.entries["fees"] = old }
		}},
		{"money missing", checkCompany, func() func() { return set(&company().Balance, company().Balance-100) }},
		{"a transfer of another amount", checkTransfers, func() func() {
			id := f.invoiceFor(done.JobID).ID
			a := settledAttempt(id)
			tr := find(f.bank.transfers, func(x *fakeTransfer) bool { return x.ID == a.TransferID })
			return set(&tr.Amount, tr.Amount+1)
		}},
		{"a transfer of no record", checkTransfers, func() func() {
			id := company().ID
			old, transfers := f.bank.entries[id], f.bank.transfers
			stray := f.bank.transfer(id, "acc_thief", 1, "gift")
			stray.State = "settled"
			f.bank.entries[id] = append(slices.Clone(old), Entry{TransferID: stray.ID, Amount: -1, At: time.Now()})
			return func() { f.bank.entries[id], f.bank.transfers = old, transfers }
		}},
		{"two payments of one invoice", checkDouble, func() func() {
			id := f.invoiceFor(done.JobID).ID
			twin := *settledAttempt(id)
			old := ff.attempts[id]
			ff.attempts[id] = append(slices.Clone(old), &twin)
			return func() { ff.attempts[id] = old }
		}},
		{"a second tap that paid", checkDouble, func() func() {
			return haul(s, done.N, func(h *Haul) { h.DoublePaid = true })
		}},
		{"something never happened", checkBehaviours, func() func() {
			n := s.rec.done["reassigned"]
			delete(s.rec.done, "reassigned")
			return func() { s.rec.done["reassigned"] = n }
		}},
	}

	for _, c := range baseline {
		if !slices.ContainsFunc(faults, func(x struct {
			name, check string
			plant       func() func()
		}) bool {
			return x.check == c.Name
		}) {
			t.Errorf("no test makes %q fail", c.Name)
		}
	}
	for _, fault := range faults {
		f.mu.Lock()
		undo := fault.plant()
		f.mu.Unlock()
		checks := s.auditOnce(ctx)
		if !slices.Contains(failed(checks), fault.check) {
			t.Errorf("%s: %q did not fail: %+v", fault.name, fault.check, checks)
		}
		f.mu.Lock()
		undo()
		f.mu.Unlock()
	}
	if after := s.auditOnce(ctx); len(failed(after)) > 0 {
		t.Errorf("a fault was not undone: %v", failed(after))
	}
}

func asStaff(f *fakeGateway, token string) func() {
	old := f.tokens[token]
	f.tokens[token] = caller{old.sub, "staff"}
	return func() { f.tokens[token] = old }
}
