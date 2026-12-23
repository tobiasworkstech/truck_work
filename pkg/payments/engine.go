package payments

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/events"
)

var (
	ErrDisabled    = errors.New("payments unavailable")
	ErrNotPayable  = errors.New("it cannot be paid in its current state")
	ErrAlreadyPaid = errors.New("already paid")
	ErrNotReturned = errors.New("only a returned payment can be reopened")
	// ErrAmountChanged means the payer confirmed another amount than the
	// record now holds.
	ErrAmountChanged = errors.New("amount_changed")
)

// sendTimeout bounds the bank calls of one attempt.
const sendTimeout = 10 * time.Second

// returnWindow is how long settled payments are checked for a late return.
const returnWindow = 30 * 24 * time.Hour

// Record is what the engine needs to know about an invoice or payout.
type Record struct {
	Status string
	Amount float64
	// PartyID is the customer paying or the driver being paid.
	PartyID string
}

// Subject adapts the engine to invoices or payouts. Every method runs inside
// the engine's transaction.
type Subject interface {
	// Lock reads the record FOR UPDATE and returns the service's not-found
	// error when it is absent.
	Lock(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Record, error)
	// CanStart applies the service's own rules under the lock.
	CanStart(ctx context.Context, tx pgx.Tx, id uuid.UUID) error
	SetStatus(ctx context.Context, tx pgx.Tx, id uuid.UUID, status string) error
	// Paid announces a settled payment; the engine calls it once per attempt.
	Paid(ctx context.Context, tx pgx.Tx, id uuid.UUID, amountCents int64) error
	// Released runs after the record went back to an unpaid status.
	Released(ctx context.Context, tx pgx.Tx, id uuid.UUID) error
}

// Options describe one kind of payment.
type Options struct {
	Kind        string // "invoice" or "payout"
	Table       string // payments table
	EventsTable string // processed webhook events
	// ToParty pays the party from the company (payouts); otherwise the party
	// pays the company (invoices).
	ToParty       bool
	PollInterval  time.Duration
	WebhookSecret string
}

// Engine runs payments of one kind. It exists with a nil provider too, so that
// earlier attempts can still be read.
//
// No transaction is ever held across a provider call: the intent is committed,
// the provider is called with the attempt's own key, and the outcome is
// recorded in a second transaction. A response, webhook or poll all end in
// Apply, which locks the record, so each change happens once.
type Engine struct {
	opt      Options
	pool     *pgxpool.Pool
	provider Provider
	subject  Subject
	pub      *events.Publisher
	audit    *audit.Recorder
	log      *slog.Logger
}

// NewEngine builds an engine; provider may be nil.
func NewEngine(opt Options, pool *pgxpool.Pool, provider Provider, subject Subject,
	pub *events.Publisher, rec *audit.Recorder, log *slog.Logger) *Engine {
	if opt.PollInterval <= 0 {
		opt.PollInterval = 30 * time.Second
	}
	return &Engine{opt: opt, pool: pool, provider: provider, subject: subject, pub: pub, audit: rec, log: log}
}

// Enabled reports whether a provider is configured. A nil engine is disabled.
func (e *Engine) Enabled() bool { return e != nil && e.provider != nil }

func (e *Engine) withTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// Start records the intent to pay the record. It returns a new attempt's id
// (the caller then calls Send) or, for a repeated request, created=false.
// clientKey is the caller's optional Idempotency-Key, expectedCents the amount
// the caller confirmed, if any. It never sets the amount: it only refuses, and
// is compared under the same lock that records the intent.
func (e *Engine) Start(ctx context.Context, subjectID uuid.UUID, clientKey string, expectedCents *int64) (paymentID uuid.UUID, created bool, err error) {
	if !e.Enabled() {
		return uuid.Nil, false, ErrDisabled
	}
	err = e.withTx(ctx, func(tx pgx.Tx) error {
		rec, err := e.subject.Lock(ctx, tx, subjectID)
		if err != nil {
			return err
		}
		if expectedCents != nil && *expectedCents != Cents(rec.Amount) {
			return ErrAmountChanged
		}
		if clientKey != "" {
			if id, err := e.findByClientKey(ctx, tx, subjectID, clientKey); err != nil || id != uuid.Nil {
				paymentID = id
				return err
			}
		}
		switch rec.Status {
		case StatusProcessing:
			paymentID, err = e.findActive(ctx, tx, subjectID)
			if err == nil && paymentID == uuid.Nil {
				err = ErrNotPayable
			}
			return err
		case StatusPaid:
			return ErrAlreadyPaid
		case StatusPending, StatusPaymentReturned:
		default:
			return ErrNotPayable
		}
		cents := Cents(rec.Amount)
		if cents <= 0 || rec.PartyID == "" {
			return ErrNotPayable
		}
		if err := e.subject.CanStart(ctx, tx, subjectID); err != nil {
			return err
		}
		p := payment{ID: uuid.New(), SubjectID: subjectID, AmountCents: cents,
			State: StateProcessing, PrevStatus: rec.Status, PartyID: rec.PartyID}
		if err := e.insert(ctx, tx, p, clientKey); err != nil {
			return err
		}
		if err := e.subject.SetStatus(ctx, tx, subjectID, StatusProcessing); err != nil {
			return err
		}
		paymentID, created = p.ID, true
		return e.audit.WriteTx(ctx, tx, audit.Entry{
			Action: e.opt.Kind + ".payment_start", Resource: e.opt.Kind, ResourceID: subjectID,
			After: map[string]any{"payment_id": p.ID, "amount_cents": cents, "simulated": true},
		})
	})
	if err != nil {
		return uuid.Nil, false, err
	}
	return paymentID, created, nil
}

// Send asks the provider to make a recorded attempt's transfer and records the
// answer. It is safe to repeat: the attempt always sends the same key. An
// error leaves the attempt processing for the poller.
func (e *Engine) Send(ctx context.Context, paymentID uuid.UUID) error {
	if !e.Enabled() {
		return ErrDisabled
	}
	// A caller that went away must not abandon a transfer half way.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	p, err := e.byID(ctx, paymentID)
	if err != nil {
		return err
	}
	if p.State != StateProcessing || p.TransferID != "" {
		return nil
	}
	company, err := e.provider.EnsureAccount(ctx, AccountCompany, AccountCompany, "Truck Work company (SIMULATED)")
	if err != nil {
		return fmt.Errorf("company account: %w", err)
	}
	kind, label := AccountCustomer, "Customer "
	if e.opt.ToParty {
		kind, label = AccountDriver, "Driver "
	}
	party, err := e.provider.EnsureAccount(ctx, kind, p.PartyID, label+p.PartyID)
	if err != nil {
		return fmt.Errorf("party account: %w", err)
	}
	req := TransferRequest{From: party, To: company, Amount: p.AmountCents,
		Reference: Reference(e.opt.Kind, p.SubjectID, p.ID)}
	if e.opt.ToParty {
		req.From, req.To = company, party
	}
	t, err := e.provider.CreateTransfer(ctx, p.Key(e.opt.Kind), req)
	if errors.Is(err, ErrRejected) {
		e.log.ErrorContext(ctx, "payment refused by the provider", "kind", e.opt.Kind, "payment_id", p.ID, "err", err)
		return e.reject(ctx, p)
	}
	if err != nil {
		return fmt.Errorf("create transfer: %w", err)
	}
	return e.Apply(ctx, "", t)
}

// reject fails an attempt the provider made no transfer for.
func (e *Engine) reject(ctx context.Context, p payment) error {
	return e.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := e.subject.Lock(ctx, tx, p.SubjectID); err != nil {
			return err
		}
		cur, err := e.lockPayment(ctx, tx, p.ID, p.SubjectID)
		if err != nil {
			return err
		}
		if cur.State != StateProcessing || cur.TransferID != "" {
			return nil
		}
		return e.fail(ctx, tx, cur, FailUnavailable)
	})
}

func (e *Engine) fail(ctx context.Context, tx pgx.Tx, p payment, code string) error {
	if err := e.setState(ctx, tx, p.ID, StateFailed, code); err != nil {
		return err
	}
	if err := e.subject.SetStatus(ctx, tx, p.SubjectID, p.PrevStatus); err != nil {
		return err
	}
	return e.subject.Released(ctx, tx, p.SubjectID)
}

// Apply records what the provider says about a transfer, whether it came from
// the create response, a webhook (eventID set) or a poll. It is independent of
// order: a state only ever moves forward, processing to settled or failed, then
// settled to returned. A transfer of the other service, or unknown, is ignored.
func (e *Engine) Apply(ctx context.Context, eventID string, t Transfer) error {
	kind, subjectID, paymentID, err := ParseReference(t.Reference)
	if err != nil || kind != e.opt.Kind {
		return nil
	}
	return e.withTx(ctx, func(tx pgx.Tx) error {
		// Record first, then payment: the order Start takes them in.
		if _, err := e.subject.Lock(ctx, tx, subjectID); err != nil {
			e.log.WarnContext(ctx, "payment for an unknown record", "kind", kind, "payment_id", paymentID, "err", err)
			return e.ignoreMissing(ctx, tx, subjectID, err)
		}
		p, err := e.lockPayment(ctx, tx, paymentID, subjectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if t.ID == "" || t.Amount != p.AmountCents || (p.TransferID != "" && p.TransferID != t.ID) {
			e.log.ErrorContext(ctx, "transfer does not match its payment; ignored",
				"kind", kind, "payment_id", p.ID, "transfer_id", t.ID, "amount_cents", t.Amount)
			return nil
		}
		if eventID != "" {
			fresh, err := e.recordEvent(ctx, tx, eventID)
			if err != nil || !fresh {
				return err
			}
		}
		if p.TransferID == "" {
			if err := e.setTransferID(ctx, tx, p.ID, t.ID); err != nil {
				return err
			}
		}
		switch {
		case p.State == StateProcessing && t.State == TransferSettled:
			if err := e.setState(ctx, tx, p.ID, StateSettled, ""); err != nil {
				return err
			}
			if err := e.subject.SetStatus(ctx, tx, subjectID, StatusPaid); err != nil {
				return err
			}
			return e.subject.Paid(ctx, tx, subjectID, p.AmountCents)
		case p.State == StateProcessing && t.State == TransferFailed:
			code := t.FailureCode
			if code == "" {
				code = FailUnavailable
			}
			return e.fail(ctx, tx, p, code)
		case (p.State == StateProcessing || p.State == StateSettled) && t.State == TransferReturned:
			return e.returned(ctx, tx, p)
		}
		return nil
	})
}

// ignoreMissing keeps a database failure an error and drops a record that does
// not exist, which no retry would bring back.
// It asks on Apply's transaction; if a database failure has aborted that, the
// question fails too and lockErr stands.
func (e *Engine) ignoreMissing(ctx context.Context, tx pgx.Tx, subjectID uuid.UUID, lockErr error) error {
	found, err := e.hasPayment(ctx, tx, subjectID)
	if err != nil || found {
		return lockErr
	}
	return nil
}

func (e *Engine) returned(ctx context.Context, tx pgx.Tx, p payment) error {
	if err := e.setState(ctx, tx, p.ID, StateReturned, FailReturned); err != nil {
		return err
	}
	if err := e.subject.SetStatus(ctx, tx, p.SubjectID, StatusPaymentReturned); err != nil {
		return err
	}
	if err := e.audit.WriteTx(ctx, tx, audit.Entry{
		Action: e.opt.Kind + ".payment_returned", Resource: e.opt.Kind, ResourceID: p.SubjectID,
		After: map[string]any{"payment_id": p.ID, "amount_cents": p.AmountCents, "simulated": true},
	}); err != nil {
		return err
	}
	return e.pub.PublishWithTx(ctx, tx, events.SubjectPaymentReturned, events.PaymentReturned{
		PaymentID:   p.ID.String(),
		Kind:        e.opt.Kind,
		SubjectID:   p.SubjectID.String(),
		PartyID:     p.PartyID,
		AmountCents: p.AmountCents,
	})
}

// Reopen puts a record whose payment was returned back to pending.
func (e *Engine) Reopen(ctx context.Context, subjectID uuid.UUID) error {
	return e.withTx(ctx, func(tx pgx.Tx) error {
		rec, err := e.subject.Lock(ctx, tx, subjectID)
		if err != nil {
			return err
		}
		if rec.Status != StatusPaymentReturned {
			return ErrNotReturned
		}
		if err := e.subject.SetStatus(ctx, tx, subjectID, StatusPending); err != nil {
			return err
		}
		if err := e.audit.WriteTx(ctx, tx, audit.Entry{
			Action: e.opt.Kind + ".payment_reopen", Resource: e.opt.Kind, ResourceID: subjectID,
		}); err != nil {
			return err
		}
		return e.subject.Released(ctx, tx, subjectID)
	})
}

// Run reconciles until ctx ends. It does nothing without a provider.
func (e *Engine) Run(ctx context.Context) {
	if !e.Enabled() {
		return
	}
	t := time.NewTicker(e.opt.PollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := e.Reconcile(ctx); err != nil && ctx.Err() == nil {
				e.log.WarnContext(ctx, "reconcile payments", "kind", e.opt.Kind, "err", err)
			}
		}
	}
}

// Reconcile handles the attempts that are due: it sends those the provider may
// never have received, and asks about the others, so a lost response or a
// missed webhook is caught up.
func (e *Engine) Reconcile(ctx context.Context) error {
	if !e.Enabled() {
		return nil
	}
	due, err := e.claimDue(ctx)
	if err != nil {
		return err
	}
	for _, p := range due {
		if err := e.check(ctx, p); err != nil {
			e.log.WarnContext(ctx, "reconcile payment", "kind", e.opt.Kind, "payment_id", p.ID, "err", err)
		}
	}
	return nil
}

func (e *Engine) check(ctx context.Context, p payment) error {
	if p.TransferID == "" {
		return e.Send(ctx, p.ID)
	}
	cctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	t, err := e.provider.Transfer(cctx, p.TransferID)
	if err != nil {
		return err
	}
	return e.Apply(ctx, "", t)
}
