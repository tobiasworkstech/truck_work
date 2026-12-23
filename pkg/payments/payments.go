// Package payments moves money for invoice-svc and payout-svc through a
// payment provider. The only provider is the SIMULATED bank (tools/bank-sim):
// no real money, institution, card or account number is involved anywhere.
package payments

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"
)

// Payment states.
const (
	StateProcessing = "processing"
	StateSettled    = "settled"
	StateFailed     = "failed"
	StateReturned   = "returned"
)

// Record statuses payments add to invoices and payouts. StatusPending and
// StatusPaid are the ones both already had.
const (
	StatusPending         = "pending"
	StatusProcessing      = "processing"
	StatusPaid            = "paid"
	StatusPaymentReturned = "payment_returned"
)

// Failure codes reported by the provider, plus one for a refused request.
const (
	FailInsufficient = "insufficient_funds"
	FailFrozen       = "account_frozen"
	FailClosed       = "account_closed"
	FailReturned     = "returned"
	FailUnavailable  = "provider_unavailable"
)

// Transfer states as the provider reports them.
const (
	TransferPending  = "pending"
	TransferSettled  = "settled"
	TransferFailed   = "failed"
	TransferReturned = "returned"
)

// Account kinds.
const (
	AccountCompany  = "company"
	AccountCustomer = "customer"
	AccountDriver   = "driver"
)

// ErrRejected means the provider refused the request and made no transfer for
// its key. Every other provider error leaves the outcome unknown.
var ErrRejected = errors.New("payment provider rejected the request")

// TransferRequest asks the provider to move cents between two accounts.
type TransferRequest struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Amount    int64  `json:"amount_cents"`
	Reference string `json:"reference"`
}

// Transfer is the provider's record of one movement.
type Transfer struct {
	ID          string `json:"id"`
	From        string `json:"from"`
	To          string `json:"to"`
	Amount      int64  `json:"amount_cents"`
	Reference   string `json:"reference"`
	State       string `json:"state"`
	FailureCode string `json:"failure_code,omitempty"`
}

// Provider is what a payment provider must offer. A real one could be added
// behind it; none exists.
type Provider interface {
	// EnsureAccount returns the owner's account, opening an empty one on
	// first use.
	EnsureAccount(ctx context.Context, kind, ownerRef, name string) (string, error)
	// CreateTransfer must return the original transfer when key repeats.
	CreateTransfer(ctx context.Context, key string, req TransferRequest) (Transfer, error)
	Transfer(ctx context.Context, id string) (Transfer, error)
}

// Cents converts an amount of the record to integer cents, rounding once.
func Cents(amount float64) int64 {
	return int64(math.Round(amount * 100))
}

// Reference names a payment attempt at the provider: "<kind>:<subject>:<payment>".
func Reference(kind string, subject, payment uuid.UUID) string {
	return kind + ":" + subject.String() + ":" + payment.String()
}

// ParseReference reverses Reference.
func ParseReference(ref string) (kind string, subject, payment uuid.UUID, err error) {
	parts := strings.Split(ref, ":")
	if len(parts) != 3 {
		return "", uuid.Nil, uuid.Nil, fmt.Errorf("not a payment reference")
	}
	if subject, err = uuid.Parse(parts[1]); err != nil {
		return "", uuid.Nil, uuid.Nil, fmt.Errorf("reference subject: %w", err)
	}
	if payment, err = uuid.Parse(parts[2]); err != nil {
		return "", uuid.Nil, uuid.Nil, fmt.Errorf("reference payment: %w", err)
	}
	return parts[0], subject, payment, nil
}
