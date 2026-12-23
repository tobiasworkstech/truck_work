//go:build integration

// Expenses and the money that pays them.
package payout

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

type trip struct {
	s   *payStack
	job uuid.UUID
}

// newTrip gives a driver a job under way. Every test uses fresh drivers.
func (s *payStack) newTrip(driver uuid.UUID) trip {
	s.t.Helper()
	job := uuid.New()
	if _, err := s.svc.repo.UpsertJobDriver(s.ctx, job, driver, 1); err != nil {
		s.t.Fatal(err)
	}
	return trip{s, job}
}

func (s *payStack) expense(job, driver uuid.UUID, cents int64) Expense {
	s.t.Helper()
	e, created, err := s.svc.SubmitExpense(s.ctx, NewExpense{ID: uuid.New(), JobID: job, DriverID: driver,
		Kind: "fuel", AmountCents: cents, Key: uuid.New()})
	if err != nil || !created {
		s.t.Fatalf("submit: %v %v", created, err)
	}
	return e
}

func (s *payStack) approve(e Expense) (Expense, error) {
	return s.svc.ApproveExpense(s.ctx, e.ID, "", "staff")
}

func (s *payStack) mustApprove(e Expense) Expense {
	s.t.Helper()
	got, err := s.approve(e)
	if err != nil {
		s.t.Fatal(err)
	}
	return got
}

func (tr trip) complete(driver uuid.UUID, amount float64) Payout {
	s := tr.s
	s.t.Helper()
	if err := s.svc.SettleCompletedJob(s.ctx, tr.job, driver, nil, nil); err != nil {
		s.t.Fatal(err)
	}
	p, err := s.svc.CreateFromJob(s.ctx, tr.job.String(), driver.String())
	if err != nil {
		s.t.Fatal(err)
	}
	if p, err = s.svc.SetAmount(s.ctx, p.ID, amount); err != nil {
		s.t.Fatal(err)
	}
	return s.read(p.ID)
}

func (s *payStack) read(id uuid.UUID) Payout {
	s.t.Helper()
	p, err := s.svc.repo.Get(s.ctx, id)
	if err != nil {
		s.t.Fatal(err)
	}
	return p
}

func (s *payStack) payoutsOf(job uuid.UUID) []Payout {
	s.t.Helper()
	rows, err := s.pool.Query(s.ctx, `SELECT id FROM payouts WHERE job_id = $1 ORDER BY created_at, id`, job)
	if err != nil {
		s.t.Fatal(err)
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			s.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	out := []Payout{}
	for _, id := range ids {
		out = append(out, s.read(id))
	}
	return out
}

func (s *payStack) settle(id uuid.UUID) {
	s.t.Helper()
	all := s.transfersFor(id)
	s.bank.Set(all[len(all)-1].ID, payments.TransferSettled, "")
	s.reconcile(id)
}

func TestIntegrationExpensePaidWithJobPayout(t *testing.T) {
	s := newPayStack(t)
	driver := uuid.New()
	tr := s.newTrip(driver)
	// Approved while the job is under way: it waits for the payout.
	early := s.mustApprove(s.expense(tr.job, driver, 1250))
	if early.PayoutID != nil {
		t.Fatalf("attached to %v before there is a payout", early.PayoutID)
	}
	p := tr.complete(driver, 100)
	late := s.mustApprove(s.expense(tr.job, driver, 5))
	s.mustApprove(late) // repeating approves nothing twice
	p = s.read(p.ID)
	if p.ExpensesCents != 1255 || p.TotalCents != 11255 || late.PayoutID == nil {
		t.Fatalf("payout = %+v", p)
	}

	code, _ := s.pay(p.ID, "")
	if code != 202 || s.one(p.ID).Amount != 11255 {
		t.Fatalf("pay = %d, amount %d", code, s.one(p.ID).Amount)
	}
	pending := s.expense(tr.job, driver, 700)
	if _, err := s.approve(pending); !errors.Is(err, ErrPayoutSent) {
		t.Fatalf("approve while processing = %v", err)
	}
	s.settle(p.ID)
	if _, err := s.approve(pending); !errors.Is(err, ErrPayoutSent) {
		t.Fatalf("approve after paid = %v", err)
	}
	if got := s.read(p.ID); got.Status != StatusPaid || got.TotalCents != 11255 {
		t.Fatalf("after settle = %+v", got)
	}
	if n := s.paidEvents(p.ID); n != 1 {
		t.Fatalf("paid events = %d", n)
	}
	if _, err := s.svc.RejectExpense(s.ctx, late.ID, "no", "staff"); !errors.Is(err, ErrDecided) {
		t.Fatalf("reject an approved expense = %v", err)
	}
}

func TestIntegrationExpenseSurvivesFailureAndReturn(t *testing.T) {
	s := newPayStack(t)
	driver := uuid.New()
	tr := s.newTrip(driver)
	p := tr.complete(driver, 10)
	s.mustApprove(s.expense(tr.job, driver, 200))

	s.pay(p.ID, "")
	s.bank.Set(s.one(p.ID).ID, payments.TransferFailed, "insufficient_funds")
	s.reconcile(p.ID)
	if got := s.read(p.ID); got.Status != StatusPending || got.TotalCents != 1200 {
		t.Fatalf("after failure = %+v", got)
	}
	s.mustApprove(s.expense(tr.job, driver, 30))
	s.pay(p.ID, "")
	s.settle(p.ID)
	all := s.transfersFor(p.ID)
	s.bank.Set(all[len(all)-1].ID, payments.TransferReturned, "account_closed")
	s.reconcile(p.ID)
	if got := s.read(p.ID); got.Status != "payment_returned" || got.TotalCents != 1230 {
		t.Fatalf("after return = %+v", got)
	}
	extra := s.expense(tr.job, driver, 1)
	if _, err := s.approve(extra); !errors.Is(err, ErrPayoutSent) {
		t.Fatalf("approve while returned = %v", err)
	}
	code, body := request(t, s.srv, "POST", "/payouts/"+p.ID.String()+"/reopen", admin, "")
	if code != 200 {
		t.Fatalf("reopen = %d %s", code, body)
	}
	s.mustApprove(extra)
	s.pay(p.ID, "")
	all = s.transfersFor(p.ID)
	if len(all) != 3 || all[0].Amount+all[1].Amount+all[2].Amount != 1200+1230+1231 {
		t.Fatalf("transfers = %+v", all)
	}
}

func TestIntegrationExpenseOfAReassignedDriver(t *testing.T) {
	s := newPayStack(t)
	bob, joe := uuid.New(), uuid.New()
	tr := s.newTrip(bob)
	before := s.mustApprove(s.expense(tr.job, bob, 500))
	unsent := s.expense(tr.job, bob, 40)
	if err := s.svc.repo.ReleaseJobDriver(s.ctx, tr.job, bob, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.svc.settleJob(s.ctx, tr.job); err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.repo.UpsertJobDriver(s.ctx, tr.job, joe, 3); err != nil {
		t.Fatal(err)
	}
	joes := tr.complete(joe, 100)
	s.mustApprove(unsent)

	all := s.payoutsOf(tr.job)
	if len(all) != 2 || joes.ExpensesCents != 0 {
		t.Fatalf("payouts = %+v", all)
	}
	var own Payout
	for _, p := range all {
		if p.Kind == KindExpenses {
			own = p
		}
	}
	if own.DriverID != bob || own.TotalCents != 540 || own.Amount != 0 {
		t.Fatalf("bob's = %+v (%v)", own, before.ID)
	}
	// Paid without waiting for any job, and only the expenses.
	if code, _ := s.pay(own.ID, ""); code != 202 || s.one(own.ID).Amount != 540 {
		t.Fatalf("pay expenses payout = %d", code)
	}
	// One approved while that is under way goes on another.
	s.mustApprove(s.expense(tr.job, bob, 7))
	if all := s.payoutsOf(tr.job); len(all) != 3 || s.read(own.ID).TotalCents != 540 {
		t.Fatalf("payouts = %+v", all)
	}
}

// The payout had a driver's expenses when the job moved to another, who
// completed it: they must not be paid to the new one.
func TestIntegrationDraftedPayoutMovesWithoutExpenses(t *testing.T) {
	s := newPayStack(t)
	bob, joe := uuid.New(), uuid.New()
	tr := s.newTrip(bob)
	p, err := s.svc.CreateFromJob(s.ctx, tr.job.String(), bob.String())
	if err != nil {
		t.Fatal(err)
	}
	if e := s.mustApprove(s.expense(tr.job, bob, 900)); e.PayoutID == nil || *e.PayoutID != p.ID {
		t.Fatalf("not on the drafted payout: %+v", e)
	}
	if _, err := s.svc.repo.UpsertJobDriver(s.ctx, tr.job, joe, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.svc.SettleCompletedJob(s.ctx, tr.job, joe, nil, nil); err != nil {
		t.Fatal(err)
	}
	moved := s.read(p.ID)
	all := s.payoutsOf(tr.job)
	if moved.DriverID != joe || moved.ExpensesCents != 0 || len(all) != 2 {
		t.Fatalf("payouts = %+v", all)
	}
}

func TestIntegrationCancelledJobExpensesPaidAlone(t *testing.T) {
	s := newPayStack(t)
	driver := uuid.New()
	tr := s.newTrip(driver)
	s.mustApprove(s.expense(tr.job, driver, 300))
	for range 2 {
		if err := s.svc.CancelJob(s.ctx, tr.job); err != nil {
			t.Fatal(err)
		}
	}
	all := s.payoutsOf(tr.job)
	if len(all) != 1 || all[0].Kind != KindExpenses || all[0].TotalCents != 300 {
		t.Fatalf("payouts = %+v", all)
	}
}

// Approving and paying at once: the money sent always equals what the payout
// says, and an expense is on the payment or refused.
func TestIntegrationApproveRacesPay(t *testing.T) {
	s := newPayStack(t)
	with, without := 0, 0
	for range 30 {
		driver := uuid.New()
		tr := s.newTrip(driver)
		p := tr.complete(driver, 1)
		e := s.expense(tr.job, driver, 50)
		var aerr error
		var wg sync.WaitGroup
		wg.Go(func() { _, aerr = s.approve(e) })
		wg.Go(func() { s.pay(p.ID, "") })
		wg.Wait()
		sent, on := s.one(p.ID).Amount, s.read(p.ID)
		switch {
		case aerr == nil && sent == 150 && on.TotalCents == 150:
			with++
		case errors.Is(aerr, ErrPayoutSent) && sent == 100 && on.TotalCents == 100:
			without++
		default:
			t.Fatalf("approve %v, sent %d, payout %+v", aerr, sent, on)
		}
	}
	t.Logf("approved first %d, paid first %d", with, without)
}

// Without a provider the same totals apply.
func TestIntegrationExpenseMarkPaidAndSettlement(t *testing.T) {
	s := newPayStack(t)
	driver, other := uuid.New(), uuid.New()
	tr := s.newTrip(driver)
	p := tr.complete(driver, 20)
	s.mustApprove(s.expense(tr.job, driver, 150))
	wrong := int64(2000)
	if _, err := s.svc.MarkPaidExpecting(s.ctx, p.ID, &wrong); !errors.Is(err, payments.ErrAmountChanged) {
		t.Fatalf("old total = %v", err)
	}
	right := int64(2150)
	if _, err := s.svc.MarkPaidExpecting(s.ctx, p.ID, &right); err != nil {
		t.Fatal(err)
	}
	// A payout with nothing on it.
	empty := s.newTrip(driver)
	zero, err := s.svc.CreateFromJob(s.ctx, empty.job.String(), driver.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.SetAmount(s.ctx, zero.ID, 0); err == nil {
		if _, err := s.svc.MarkPaidExpecting(s.ctx, zero.ID, nil); !errors.Is(err, ErrNothingToPay) {
			t.Fatalf("pay nothing = %v", err)
		}
	}

	today := s.read(p.ID).PaidAt.UTC().Format(dateLayout)
	if _, err := s.svc.AddAdjustment(s.ctx, Adjustment{DriverID: driver, AmountCents: -100, Reason: "advance", Date: today}, "staff"); err != nil {
		t.Fatal(err)
	}
	period, _ := parsePeriod(today, today, time.UTC)
	got, err := s.svc.Settlement(s.ctx, driver, period)
	if err != nil {
		t.Fatal(err)
	}
	want := SettlementTotals{AmountCents: 2000, ExpensesCents: 150, AdjustmentsCents: -100, TotalCents: 2050}
	if len(got.Lines) != 1 || got.Totals != want {
		t.Fatalf("settlement = %+v", got)
	}
	if none, _ := s.svc.Settlement(s.ctx, other, period); len(none.Lines)+len(none.Adjustments) != 0 {
		t.Fatalf("another driver's statement = %+v", none)
	}
}
