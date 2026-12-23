package tickets

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/events"
)

const (
	ReviewNone      = "none"
	ReviewConfirmed = "confirmed"
	ReviewDisputed  = "disputed"
	ReviewResolved  = "resolved"

	OutcomeUpheld   = "upheld"
	OutcomeAdjusted = "adjusted"
	// OutcomeDeclined: nothing changes.
	OutcomeDeclined = "declined"

	maxReviewText = 500
)

var (
	ErrNotCompleted = errors.New("ticket is not completed")
	ErrReviewState  = errors.New("the ticket cannot be reviewed that way now")
)

type reviewAction string

const (
	actConfirm reviewAction = "confirm"
	actDispute reviewAction = "dispute"
	actResolve reviewAction = "resolve"
)

// nextReview is the review state machine. changed is false for a repeat that
// is answered as done.
func nextReview(from string, act reviewAction) (to string, changed bool, err error) {
	switch {
	case act == actConfirm && from == ReviewNone:
		return ReviewConfirmed, true, nil
	case act == actConfirm && from == ReviewConfirmed:
		return from, false, nil
	case act == actDispute && from == ReviewNone:
		return ReviewDisputed, true, nil
	case act == actDispute && from == ReviewDisputed:
		return from, false, nil
	case act == actResolve && from == ReviewDisputed:
		return ReviewResolved, true, nil
	}
	return from, false, ErrReviewState
}

// reviewText trims what either side wrote; ok is false unless 1..500
// characters remain.
func reviewText(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	return s, n >= 1 && n <= maxReviewText && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// hideReview leaves the progress of a review and none of what was written, for
// readers who are not the customer or staff.
func (t *Ticket) hideReview() {
	t.DisputedAt, t.ResolvedAt = nil, nil
	t.DisputeReason, t.ResolvedNote, t.ResolvedOutcome = "", "", ""
}

// review moves a ticket through its review under a row lock. customerID, when
// given, must own the ticket.
func (s *Service) review(ctx context.Context, id uuid.UUID, customerID *uuid.UUID, act reviewAction, text, outcome string) (Ticket, error) {
	var t Ticket
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		t, err = scanTicket(tx.QueryRow(ctx, `SELECT `+ticketCols+` FROM tickets WHERE id = $1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock ticket: %w", err)
		}
		if customerID != nil && (t.CustomerID == nil || *t.CustomerID != *customerID) {
			return ErrNotFound
		}
		if t.Status != StatusCompleted {
			return ErrNotCompleted
		}
		to, changed, err := nextReview(t.ReviewStatus, act)
		if err != nil || !changed {
			return err
		}
		set := `review_status = $2`
		args := []any{id, to}
		switch act {
		case actDispute:
			set += `, disputed_at = now(), dispute_reason = $3`
			args = append(args, text)
		case actResolve:
			set += `, resolved_at = now(), resolved_note = $3, resolved_outcome = $4`
			args = append(args, text, outcome)
		}
		t, err = scanTicket(tx.QueryRow(ctx,
			`UPDATE tickets SET `+set+`, updated_at = now() WHERE id = $1 RETURNING `+ticketCols, args...))
		if err != nil {
			return fmt.Errorf("review ticket: %w", err)
		}
		// Neither the audit entry nor the event carries the text.
		if err := s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "ticket." + string(act), Resource: "ticket", ResourceID: id,
			After: map[string]any{"review_status": to, "outcome": outcome},
		}); err != nil {
			return err
		}
		customer := ""
		if t.CustomerID != nil {
			customer = t.CustomerID.String()
		}
		now := time.Now().UTC()
		switch act {
		case actDispute:
			return s.pub.PublishWithTx(ctx, tx, events.SubjectTicketDisputed, events.TicketDisputed{
				TicketID: t.ID.String(), JobID: t.JobID.String(), CustomerID: customer, At: now,
			})
		case actResolve:
			return s.pub.PublishWithTx(ctx, tx, events.SubjectDisputeResolved, events.DisputeResolved{
				TicketID: t.ID.String(), JobID: t.JobID.String(), CustomerID: customer, Outcome: outcome, At: now,
			})
		}
		return nil
	})
	if err != nil {
		return Ticket{}, err
	}
	return t, nil
}

func (s *Service) Confirm(ctx context.Context, id uuid.UUID, customerID *uuid.UUID) (Ticket, error) {
	return s.review(ctx, id, customerID, actConfirm, "", "")
}

func (s *Service) Dispute(ctx context.Context, id uuid.UUID, customerID *uuid.UUID, reason string) (Ticket, error) {
	return s.review(ctx, id, customerID, actDispute, reason, "")
}

func (s *Service) Resolve(ctx context.Context, id uuid.UUID, note, outcome string) (Ticket, error) {
	return s.review(ctx, id, nil, actResolve, note, outcome)
}

func validOutcome(o string) bool {
	return o == OutcomeUpheld || o == OutcomeAdjusted || o == OutcomeDeclined
}
