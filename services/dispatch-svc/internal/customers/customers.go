package customers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/keycloak"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/invite"
)

var ErrNotFound = errors.New("customer not found")

type Customer struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type CreateInput struct {
	Name string `json:"name"`
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

func (r *Repo) Create(ctx context.Context, in CreateInput) (Customer, error) {
	return r.CreateWithID(ctx, uuid.New(), in)
}

// CreateWithID inserts a customer under a caller-supplied id. Onboarding
// passes the Keycloak user `sub` here so `customers.id == JWT.sub` and
// server-side customer scoping resolves for the new account.
func (r *Repo) CreateWithID(ctx context.Context, id uuid.UUID, in CreateInput) (Customer, error) {
	c := Customer{
		ID:   id,
		Name: in.Name,
	}
	err := r.pool.QueryRow(ctx, `
		INSERT INTO customers (id, name)
		VALUES ($1, $2)
		RETURNING created_at, updated_at
	`, c.ID, c.Name).Scan(&c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return Customer{}, fmt.Errorf("insert customer: %w", err)
	}
	return c, nil
}

func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Customer, error) {
	var c Customer
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, created_at, updated_at
		FROM customers WHERE id = $1
	`, id).Scan(&c.ID, &c.Name, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Customer{}, ErrNotFound
	}
	if err != nil {
		return Customer{}, fmt.Errorf("select customer: %w", err)
	}
	return c, nil
}

func (r *Repo) List(ctx context.Context) ([]Customer, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, created_at, updated_at
		FROM customers
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list customers: %w", err)
	}
	defer rows.Close()
	var out []Customer
	for rows.Next() {
		var c Customer
		if err := rows.Scan(&c.ID, &c.Name, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan customer: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListFilter / Page mirror the dispatch jobs keyset pagination so the admin
// list can page large customer sets. Bare List (above) still returns all
// rows for name lookups + dropdowns.
type ListFilter struct {
	Limit  int
	Cursor cursor.Cursor
}

type Page struct {
	Customers []Customer
	Next      cursor.Cursor
}

// ListPage returns one keyset page ordered by (created_at, id) DESC, with a
// continuation cursor when more rows remain.
func (r *Repo) ListPage(ctx context.Context, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, created_at, updated_at
		FROM customers
		WHERE ($1::timestamptz IS NULL
		       OR created_at < $1::timestamptz
		       OR (created_at = $1::timestamptz AND id < $2::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $3
	`, nullableTime(f.Cursor), nullableID(f.Cursor), limit+1)
	if err != nil {
		return Page{}, fmt.Errorf("list customers page: %w", err)
	}
	defer rows.Close()
	out := []Customer{}
	for rows.Next() {
		var c Customer
		if err := rows.Scan(&c.ID, &c.Name, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return Page{}, fmt.Errorf("scan customer: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	var next cursor.Cursor
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = cursor.FromRow(last.CreatedAt, last.ID)
	}
	return Page{Customers: out, Next: next}, nil
}

func nullableTime(c cursor.Cursor) any {
	if c.Empty() {
		return nil
	}
	return c.Time
}

func nullableID(c cursor.Cursor) any {
	if c.Empty() {
		return nil
	}
	return c.ID
}

// customerRepo is the storage seam the Service depends on so Onboard is
// unit-testable with a fake repo. *Repo satisfies it.
type customerRepo interface {
	Create(ctx context.Context, in CreateInput) (Customer, error)
	CreateWithID(ctx context.Context, id uuid.UUID, in CreateInput) (Customer, error)
	Get(ctx context.Context, id uuid.UUID) (Customer, error)
	List(ctx context.Context) ([]Customer, error)
	ListPage(ctx context.Context, f ListFilter) (Page, error)
}

// Provisioner is the identity half of onboarding (a Keycloak Admin
// client in production). Consumer interface so the orchestration is
// testable with a fake; *keycloak.Client satisfies it.
type Provisioner interface {
	ProvisionUser(ctx context.Context, in keycloak.ProvisionUserInput) (userID string, err error)
	DeleteUser(ctx context.Context, userID string) error
}

// ContactSink persists channel-native contact info for a newly
// provisioned identity so notification-svc can resolve recipients.
// Implemented by contacts.Repo.
type ContactSink interface {
	Upsert(ctx context.Context, sub uuid.UUID, email, phone string) error
}

type Service struct {
	repo     customerRepo
	idp      Provisioner
	loginURL string
	contacts ContactSink
	invites  invite.Sender
}

func NewService(repo *Repo) *Service {
	return &Service{repo: repo}
}

// WithIdentity enables operator-driven onboarding by attaching an
// identity provider. Without it, Onboard falls back to a DB-only record.
func (s *Service) WithIdentity(idp Provisioner, loginURL string) *Service {
	s.idp = idp
	s.loginURL = loginURL
	return s
}

// WithContacts records onboarded emails in contact_info so the
// notification pipeline has a deliverable address for the new account.
func (s *Service) WithContacts(sink ContactSink) *Service {
	s.contacts = sink
	return s
}

// WithInvites attaches an invite Sender (SMTP-backed) so the temp
// password is emailed directly. Without it, onboarding still returns
// the invite for the admin SPA to display.
func (s *Service) WithInvites(sender invite.Sender) *Service {
	s.invites = sender
	return s
}

func (s *Service) Create(ctx context.Context, in CreateInput) (Customer, error) {
	return s.repo.Create(ctx, in)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Customer, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) List(ctx context.Context) ([]Customer, error) {
	return s.repo.List(ctx)
}

func (s *Service) ListPage(ctx context.Context, f ListFilter) (Page, error) {
	return s.repo.ListPage(ctx, f)
}

// OnboardInput is the operator-supplied request to bring on a customer.
// Phone is optional (E.164) — recorded in contact_info for SMS.
type OnboardInput struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Phone string `json:"phone"`
}

// Invite is relayed to the new customer. TempPassword is a one-time
// secret they must change on first login; only ever returned here.
type Invite struct {
	Username     string `json:"username"`
	Email        string `json:"email"`
	TempPassword string `json:"temp_password"`
	LoginURL     string `json:"login_url,omitempty"`
}

// Onboard provisions a customer: a Keycloak login (customer role, forced
// password reset) plus the `customers` row keyed on the returned `sub`,
// so the two halves of the identity are linked. Orphan identities are
// cleaned up if the row write fails. Without an identity provider it
// degrades to a plain DB record and a nil invite.
func (s *Service) Onboard(ctx context.Context, in OnboardInput) (Customer, *Invite, error) {
	if s.idp == nil {
		c, err := s.repo.Create(ctx, CreateInput{Name: in.Name})
		return c, nil, err
	}

	tempPassword, err := keycloak.TempPassword()
	if err != nil {
		return Customer{}, nil, err
	}
	first, last := keycloak.SplitName(in.Name)
	sub, err := s.idp.ProvisionUser(ctx, keycloak.ProvisionUserInput{
		Username:     in.Email,
		Email:        in.Email,
		FirstName:    first,
		LastName:     last,
		Role:         "customer",
		TempPassword: tempPassword,
	})
	if err != nil {
		return Customer{}, nil, err
	}
	id, err := uuid.Parse(sub)
	if err != nil {
		_ = s.idp.DeleteUser(ctx, sub)
		return Customer{}, nil, fmt.Errorf("keycloak sub %q is not a uuid: %w", sub, err)
	}
	// Contact row goes in before the customer row: if the row write
	// fails and we clean up the identity, an orphaned contact_info row
	// is harmless (keyed by sub, no FK) and idempotent on retry.
	if s.contacts != nil {
		if err := s.contacts.Upsert(ctx, id, in.Email, in.Phone); err != nil {
			_ = s.idp.DeleteUser(ctx, sub)
			return Customer{}, nil, fmt.Errorf("record contact info: %w", err)
		}
	}
	c, err := s.repo.CreateWithID(ctx, id, CreateInput{Name: in.Name})
	if err != nil {
		_ = s.idp.DeleteUser(ctx, sub)
		return Customer{}, nil, err
	}
	inv := &Invite{
		Username:     in.Email,
		Email:        in.Email,
		TempPassword: tempPassword,
		LoginURL:     s.loginURL,
	}
	// Email the invite directly (best-effort; the temp password never
	// touches the event bus). On-screen invite is the fallback.
	if s.invites != nil {
		_ = s.invites.Send(ctx, invite.Details{
			To: inv.Email, Username: inv.Username,
			TempPassword: inv.TempPassword, LoginURL: inv.LoginURL, Role: "customer",
		})
	}
	return c, inv, nil
}
