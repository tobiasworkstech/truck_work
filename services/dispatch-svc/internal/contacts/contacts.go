// Package contacts owns the contact_info table: channel-native
// addresses (email, phone) keyed by JWT sub. Onboarding writes rows;
// the internal HTTP endpoint serves them to notification-svc, which
// has no other way to turn an event's user sub into a deliverable
// address.
package contacts

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("contact not found")

type Contact struct {
	Sub   uuid.UUID `json:"sub"`
	Email string    `json:"email,omitempty"`
	Phone string    `json:"phone,omitempty"`
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

// Upsert merges contact facts: empty fields never erase known ones, so
// onboarding (email only) and a later phone capture compose.
func (r *Repo) Upsert(ctx context.Context, sub uuid.UUID, email, phone string) error {
	q := `
		INSERT INTO contact_info (sub, email, phone, updated_at)
		VALUES ($1, NULLIF($2, ''), NULLIF($3, ''), now())
		ON CONFLICT (sub) DO UPDATE SET
			email      = COALESCE(NULLIF(EXCLUDED.email, ''), contact_info.email),
			phone      = COALESCE(NULLIF(EXCLUDED.phone, ''), contact_info.phone),
			updated_at = now()
	`
	if _, err := r.pool.Exec(ctx, q, sub, email, phone); err != nil {
		return fmt.Errorf("upsert contact: %w", err)
	}
	return nil
}

func (r *Repo) Get(ctx context.Context, sub uuid.UUID) (Contact, error) {
	var c Contact
	var email, phone *string
	err := r.pool.QueryRow(ctx,
		`SELECT sub, email, phone FROM contact_info WHERE sub = $1`, sub,
	).Scan(&c.Sub, &email, &phone)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, fmt.Errorf("select contact: %w", err)
	}
	if email != nil {
		c.Email = *email
	}
	if phone != nil {
		c.Phone = *phone
	}
	return c, nil
}
