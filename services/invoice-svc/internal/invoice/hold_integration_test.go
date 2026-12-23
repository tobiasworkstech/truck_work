//go:build integration

package invoice

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

func (s *payStack) jobInvoice(amount float64) (Invoice, uuid.UUID) {
	s.t.Helper()
	job := uuid.New()
	inv, err := s.svc.CreateFromJob(s.ctx, job.String(), ownerID)
	if err != nil {
		s.t.Fatal(err)
	}
	if amount > 0 {
		if inv, err = s.svc.SetAmount(s.ctx, inv.ID, amount); err != nil {
			s.t.Fatal(err)
		}
	}
	return inv, job
}

func (s *payStack) dispute(job uuid.UUID, resolved bool) {
	s.t.Helper()
	if err := s.svc.RecordDispute(s.ctx, job, resolved); err != nil {
		s.t.Error(err)
	}
}

func TestIntegrationDisputeHoldsInvoice(t *testing.T) {
	s := newPayStack(t, true)
	inv, job := s.jobInvoice(50)
	s.dispute(job, false)
	s.dispute(job, false) // delivered twice

	got := s.get(inv.ID, customer)
	if !got.OnHold || got.Payable || got.Disputed {
		t.Fatalf("held, as the customer sees it: %+v", got)
	}
	if code, body := s.pay(inv.ID, customer, ""); code != 409 || !strings.Contains(body, "hold") {
		t.Fatalf("pay held = %d %s", code, body)
	}
	if _, err := s.svc.SetAmount(s.ctx, inv.ID, 40); !errors.Is(err, ErrOnHold) {
		t.Fatalf("amount of a held invoice = %v", err)
	}
	if n := len(s.transfersFor(inv.ID)); n != 0 {
		t.Fatalf("transfers = %d", n)
	}

	s.dispute(job, true)
	s.dispute(job, false) // a late copy must not hold it again
	if got := s.get(inv.ID, customer); got.OnHold || !got.Payable {
		t.Fatalf("after resolve: %+v", got)
	}
	if code, body := s.pay(inv.ID, customer, ""); code != 202 {
		t.Fatalf("pay after resolve = %d %s", code, body)
	}
}

func TestIntegrationDisputeBeforeInvoiceAndOutOfOrder(t *testing.T) {
	s := newPayStack(t, true)
	early := uuid.New()
	s.dispute(early, false)
	inv, err := s.svc.CreateFromJob(s.ctx, early.String(), ownerID)
	if err != nil || !s.get(inv.ID, admin).OnHold {
		t.Fatalf("invoice created after its dispute: %+v %v", inv, err)
	}

	// The resolution arrives first.
	reversed := uuid.New()
	s.dispute(reversed, true)
	s.dispute(reversed, false)
	inv, err = s.svc.CreateFromJob(s.ctx, reversed.String(), ownerID)
	if err != nil || s.get(inv.ID, admin).OnHold {
		t.Fatalf("resolved before it was disputed: %+v %v", inv, err)
	}
}

// Dispute and pay at once, in either order: either the payment started first
// and runs on, or nothing started and the invoice is held.
func TestIntegrationDisputeRacesPay(t *testing.T) {
	s := newPayStack(t, true)
	paid, held := 0, 0
	for i := range 30 {
		inv, job := s.jobInvoice(10)
		var code int
		var wg sync.WaitGroup
		wg.Go(func() { code, _ = s.pay(inv.ID, customer, "") })
		// Spread the dispute over both sides of the payment start.
		wg.Go(func() {
			time.Sleep(time.Duration(i%10) * time.Millisecond)
			s.dispute(job, false)
		})
		wg.Wait()
		got := s.get(inv.ID, admin)
		n := len(s.transfersFor(inv.ID))
		switch {
		case code == 202 && n == 1 && !got.OnHold && got.Disputed:
			paid++
		case code == 409 && n == 0 && got.OnHold:
			held++
		default:
			t.Fatalf("code %d, transfers %d, invoice %+v", code, n, got)
		}
	}
	t.Logf("paid first %d, held first %d", paid, held)
}

// A payment under way runs on, and if it fails the hold applies again.
func TestIntegrationHoldReturnsWhenPaymentFails(t *testing.T) {
	s := newPayStack(t, true)
	inv, job := s.jobInvoice(25)
	if code, body := s.pay(inv.ID, customer, ""); code != 202 {
		t.Fatalf("pay = %d %s", code, body)
	}
	s.dispute(job, false)
	if got := s.get(inv.ID, admin); got.OnHold || !got.Disputed {
		t.Fatalf("while processing: %+v", got)
	}
	all := s.transfersFor(inv.ID)
	s.webhook("fail-"+inv.ID.String(), s.bank.Set(all[0].ID, payments.TransferFailed, "insufficient_funds"))
	got := s.get(inv.ID, admin)
	if !got.OnHold || got.Payable {
		t.Fatalf("after failure: %+v", got)
	}
	if code, _ := s.pay(inv.ID, customer, ""); code != 409 {
		t.Fatalf("pay again = %d", code)
	}
}
