package drivers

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

var ErrNotFound = errors.New("driver not found")

type Driver struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Status string    `json:"status"`
	OnDuty bool      `json:"on_duty"`
	// ActiveJobs counts jobs accepted and not yet finished.
	ActiveJobs int       `json:"active_jobs"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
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

func (r *Repo) Create(ctx context.Context, in CreateInput) (Driver, error) {
	return r.CreateWithID(ctx, uuid.New(), in)
}

// CreateWithID inserts a driver under a caller-supplied id. Onboarding
// passes the Keycloak user `sub` here so `drivers.id == JWT.sub` and
// server-side driver scoping resolves for the new account.
func (r *Repo) CreateWithID(ctx context.Context, id uuid.UUID, in CreateInput) (Driver, error) {
	d := Driver{
		ID:     id,
		Name:   in.Name,
		Status: "available",
		OnDuty: true,
	}
	err := r.pool.QueryRow(ctx, `
		INSERT INTO drivers (id, name, status)
		VALUES ($1, $2, $3)
		RETURNING created_at, updated_at
	`, d.ID, d.Name, d.Status).Scan(&d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return Driver{}, fmt.Errorf("insert driver: %w", err)
	}
	return d, nil
}

func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Driver, error) {
	var d Driver
	err := scanDriver(r.pool.QueryRow(ctx, driverView+` WHERE d.id = $1`, id), &d)
	if errors.Is(err, pgx.ErrNoRows) {
		return Driver{}, ErrNotFound
	}
	if err != nil {
		return Driver{}, fmt.Errorf("select driver: %w", err)
	}
	return d, nil
}

func (r *Repo) List(ctx context.Context) ([]Driver, error) {
	rows, err := r.pool.Query(ctx, driverView+` ORDER BY d.created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list drivers: %w", err)
	}
	defer rows.Close()
	var out []Driver
	for rows.Next() {
		var d Driver
		if err := scanDriver(rows, &d); err != nil {
			return nil, fmt.Errorf("scan driver: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// driverView is a driver with the number of trips they are on.
const driverView = `SELECT d.id, d.name, d.status, d.on_duty,
	(SELECT count(*) FROM jobs j WHERE j.driver_id = d.id
	   AND j.status IN ('accepted','en_route','on_site','en_route_dropoff')),
	d.created_at, d.updated_at
	FROM drivers d`

func scanDriver(s interface{ Scan(...any) error }, d *Driver) error {
	return s.Scan(&d.ID, &d.Name, &d.Status, &d.OnDuty, &d.ActiveJobs, &d.CreatedAt, &d.UpdatedAt)
}

// SetDuty puts a driver on or off duty. duty_changed_at moves only when the
// value does.
func (r *Repo) SetDuty(ctx context.Context, id uuid.UUID, onDuty bool) (Driver, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE drivers SET
			duty_changed_at = CASE WHEN on_duty <> $2 THEN now() ELSE duty_changed_at END,
			updated_at      = CASE WHEN on_duty <> $2 THEN now() ELSE updated_at END,
			on_duty = $2
		WHERE id = $1
	`, id, onDuty)
	if err != nil {
		return Driver{}, fmt.Errorf("set duty: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return Driver{}, ErrNotFound
	}
	return r.Get(ctx, id)
}

// ListFilter / Page add keyset pagination for the admin list. Bare List
// (above) still returns all rows for dropdowns + name lookups.
type ListFilter struct {
	Limit  int
	Cursor cursor.Cursor
}

type Page struct {
	Drivers []Driver
	Next    cursor.Cursor
}

// ListPage returns one keyset page ordered by (created_at, id) DESC, with a
// continuation cursor when more rows remain.
func (r *Repo) ListPage(ctx context.Context, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := r.pool.Query(ctx, driverView+`
		WHERE ($1::timestamptz IS NULL
		       OR d.created_at < $1::timestamptz
		       OR (d.created_at = $1::timestamptz AND d.id < $2::uuid))
		ORDER BY d.created_at DESC, d.id DESC
		LIMIT $3
	`, nullableTime(f.Cursor), nullableID(f.Cursor), limit+1)
	if err != nil {
		return Page{}, fmt.Errorf("list drivers page: %w", err)
	}
	defer rows.Close()
	out := []Driver{}
	for rows.Next() {
		var d Driver
		if err := scanDriver(rows, &d); err != nil {
			return Page{}, fmt.Errorf("scan driver: %w", err)
		}
		out = append(out, d)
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
	return Page{Drivers: out, Next: next}, nil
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

// driverRepo is the storage seam the Service depends on, so Onboard can
// be unit-tested with a fake repo. *Repo satisfies it.
type driverRepo interface {
	Create(ctx context.Context, in CreateInput) (Driver, error)
	CreateWithID(ctx context.Context, id uuid.UUID, in CreateInput) (Driver, error)
	Get(ctx context.Context, id uuid.UUID) (Driver, error)
	List(ctx context.Context) ([]Driver, error)
	ListPage(ctx context.Context, f ListFilter) (Page, error)
	SetDuty(ctx context.Context, id uuid.UUID, onDuty bool) (Driver, error)
}

// Provisioner is the identity half of onboarding (a Keycloak Admin
// client in production). Defined here as a consumer interface so the
// orchestration is testable with a fake. *keycloak.Client satisfies it.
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
	repo     driverRepo
	idp      Provisioner // nil = no identity provider (dev / auth off)
	loginURL string      // shown in the invite so the driver knows where to sign in
	contacts ContactSink
	invites  invite.Sender
}

func NewService(repo *Repo) *Service {
	return &Service{repo: repo}
}

// WithIdentity enables operator-driven onboarding by attaching an
// identity provider. Without it, Onboard falls back to a DB-only record
// (the legacy dev behavior).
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

func (s *Service) Create(ctx context.Context, in CreateInput) (Driver, error) {
	return s.repo.Create(ctx, in)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Driver, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) List(ctx context.Context) ([]Driver, error) {
	return s.repo.List(ctx)
}

func (s *Service) ListPage(ctx context.Context, f ListFilter) (Page, error) {
	return s.repo.ListPage(ctx, f)
}

func (s *Service) SetDuty(ctx context.Context, id uuid.UUID, onDuty bool) (Driver, error) {
	return s.repo.SetDuty(ctx, id, onDuty)
}

// OnboardInput is the operator-supplied request to bring a new driver
// onto the platform. Phone is optional (E.164) — when present it's
// recorded in contact_info so the driver receives SMS notifications.
type OnboardInput struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Phone string `json:"phone"`
}

// Invite is what the admin relays to the new driver. TempPassword is a
// one-time secret the driver must change on first login; it is only ever
// returned in this response (never stored, never logged).
type Invite struct {
	Username     string `json:"username"`
	Email        string `json:"email"`
	TempPassword string `json:"temp_password"`
	LoginURL     string `json:"login_url,omitempty"`
}

// Onboard provisions a new driver. With an identity provider attached it
// creates the Keycloak login (driver role, forced password reset), then
// writes the `drivers` row keyed on the returned `sub` so the two halves
// of the identity are linked. If the row write fails after the Keycloak
// user was created, the orphan identity is deleted so a retry is clean.
//
// Without an identity provider (dev / auth disabled) it degrades to a
// plain DB record and returns a nil invite.
func (s *Service) Onboard(ctx context.Context, in OnboardInput) (Driver, *Invite, error) {
	if s.idp == nil {
		d, err := s.repo.Create(ctx, CreateInput{Name: in.Name})
		return d, nil, err
	}

	tempPassword, err := keycloak.TempPassword()
	if err != nil {
		return Driver{}, nil, err
	}
	first, last := keycloak.SplitName(in.Name)
	sub, err := s.idp.ProvisionUser(ctx, keycloak.ProvisionUserInput{
		Username:     in.Email, // email-as-username keeps onboarding to one field
		Email:        in.Email,
		FirstName:    first,
		LastName:     last,
		Role:         "driver",
		TempPassword: tempPassword,
	})
	if err != nil {
		return Driver{}, nil, err
	}
	id, err := uuid.Parse(sub)
	if err != nil {
		_ = s.idp.DeleteUser(ctx, sub)
		return Driver{}, nil, fmt.Errorf("keycloak sub %q is not a uuid: %w", sub, err)
	}
	// Contact row goes in before the driver row: if the row write fails
	// and we clean up the identity, an orphaned contact_info row is
	// harmless (keyed by sub, no FK) and idempotent on retry.
	if s.contacts != nil {
		if err := s.contacts.Upsert(ctx, id, in.Email, in.Phone); err != nil {
			_ = s.idp.DeleteUser(ctx, sub)
			return Driver{}, nil, fmt.Errorf("record contact info: %w", err)
		}
	}
	d, err := s.repo.CreateWithID(ctx, id, CreateInput{Name: in.Name})
	if err != nil {
		// Compensate: the identity exists but the business row doesn't.
		_ = s.idp.DeleteUser(ctx, sub)
		return Driver{}, nil, err
	}
	inv := &Invite{
		Username:     in.Email,
		Email:        in.Email,
		TempPassword: tempPassword,
		LoginURL:     s.loginURL,
	}
	// Email the invite directly (best-effort — the account exists and the
	// admin SPA shows the invite regardless). The temp password never
	// touches the event bus.
	if s.invites != nil {
		_ = s.invites.Send(ctx, invite.Details{
			To: inv.Email, Username: inv.Username,
			TempPassword: inv.TempPassword, LoginURL: inv.LoginURL, Role: "driver",
		})
	}
	return d, inv, nil
}
