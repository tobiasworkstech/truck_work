package invoice

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

// PaymentOptions configure the engine that pays invoices: the customer pays
// the company.
func PaymentOptions(cfg payments.Config) payments.Options {
	return payments.Options{
		Kind:          "invoice",
		Table:         "invoice_payments",
		EventsTable:   "invoice_payment_events",
		PollInterval:  cfg.PollInterval,
		WebhookSecret: cfg.WebhookSecret,
	}
}

// PaymentSubject adapts invoices to payments.Engine.
type PaymentSubject struct{ svc *Service }

func NewPaymentSubject(svc *Service) PaymentSubject { return PaymentSubject{svc: svc} }

func (p PaymentSubject) Lock(ctx context.Context, tx pgx.Tx, id uuid.UUID) (payments.Record, error) {
	inv, err := p.svc.repo.GetForUpdateTx(ctx, tx, id)
	if err != nil {
		return payments.Record{}, err
	}
	rec := payments.Record{Status: inv.Status, Amount: inv.Amount}
	if inv.CustomerID != nil {
		rec.PartyID = *inv.CustomerID
	}
	return rec, nil
}

// CanStart refuses a disputed invoice. The engine has locked the row.
func (p PaymentSubject) CanStart(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	inv, err := p.svc.repo.GetForUpdateTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if inv.Disputed {
		return ErrOnHold
	}
	return nil
}

func (p PaymentSubject) SetStatus(ctx context.Context, tx pgx.Tx, id uuid.UUID, status string) error {
	return p.svc.repo.SetStatusTx(ctx, tx, id, status)
}

// Paid publishes invoices.paid in the transaction that settles.
func (p PaymentSubject) Paid(ctx context.Context, tx pgx.Tx, id uuid.UUID, cents int64) error {
	inv, err := p.svc.repo.GetForUpdateTx(ctx, tx, id)
	if err != nil {
		return err
	}
	customerID := ""
	if inv.CustomerID != nil {
		customerID = *inv.CustomerID
	}
	if err := p.svc.pub.PublishWithTx(ctx, tx, events.SubjectInvoicePaid, events.InvoicePaid{
		InvoiceID: id.String(), CustomerID: customerID, Amount: inv.Amount,
		AmountCents: cents, PaidAt: time.Now().UTC(),
	}); err != nil {
		return fmt.Errorf("publish invoice paid: %w", err)
	}
	return nil
}

func (p PaymentSubject) Released(context.Context, pgx.Tx, uuid.UUID) error { return nil }

// payableStatus reports whether a payment may be started from status.
func payableStatus(status string, amount float64, customerID *string) bool {
	return (status == StatusPending || status == payments.StatusPaymentReturned) &&
		payments.Cents(amount) > 0 && customerID != nil && *customerID != ""
}
