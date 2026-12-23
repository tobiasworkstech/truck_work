package truck

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

var (
	ErrNotFound          = errors.New("truck not found")
	ErrInvalidTransition = errors.New("invalid truck status transition")
)

const (
	StatusAvailable   = "available"
	StatusInUse       = "in_use"
	StatusMaintenance = "maintenance"
	StatusRetired     = "retired"
)

func validStatus(s string) bool {
	switch s {
	case StatusAvailable, StatusInUse, StatusMaintenance, StatusRetired:
		return true
	}
	return false
}

// validTransition is the truck FSM. Same-status writes are no-ops and
// always legal; retired is terminal (a truck comes back to the fleet
// as a new record, keeping its history intact).
func validTransition(from, to string) bool {
	if from == to {
		return true
	}
	switch from {
	case StatusAvailable:
		return to == StatusInUse || to == StatusMaintenance || to == StatusRetired
	case StatusInUse:
		return to == StatusAvailable || to == StatusMaintenance
	case StatusMaintenance:
		return to == StatusAvailable || to == StatusRetired
	default:
		return false
	}
}

type Item struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Status    string    `json:"status"`
	Location  *string   `json:"location"`
	DriverID  *string   `json:"driver_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type CreateInput struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Status   string  `json:"status"`
	Location *string `json:"location"`
	DriverID *string `json:"driver_id"`
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

func (r *Repo) Create(ctx context.Context, it Item) error {
	q := `INSERT INTO trucks (id, name, type, status, location, driver_id, created_at, updated_at) 
		  VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	_, err := r.pool.Exec(ctx, q, it.ID, it.Name, it.Type, it.Status, it.Location, it.DriverID, it.CreatedAt, it.UpdatedAt)
	return err
}

func (r *Repo) List(ctx context.Context) ([]Item, error) {
	q := `SELECT id, name, type, status, location, driver_id, created_at, updated_at FROM trucks ORDER BY created_at DESC`
	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []Item
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.ID, &it.Name, &it.Type, &it.Status, &it.Location, &it.DriverID, &it.CreatedAt, &it.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Item, error) {
	q := `SELECT id, name, type, status, location, driver_id, created_at, updated_at FROM trucks WHERE id = $1`
	var it Item
	err := r.pool.QueryRow(ctx, q, id).Scan(&it.ID, &it.Name, &it.Type, &it.Status, &it.Location, &it.DriverID, &it.CreatedAt, &it.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return it, ErrNotFound
	}
	return it, err
}

// UpdateStatus applies an FSM-checked status transition. The row is
// locked (SELECT … FOR UPDATE) so two concurrent transitions can't
// both observe the same `from` — mirrors the jobs status path.
func (r *Repo) UpdateStatus(ctx context.Context, id uuid.UUID, status string) (Item, error) {
	var it Item
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return it, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var from string
	err = tx.QueryRow(ctx, `SELECT status FROM trucks WHERE id = $1 FOR UPDATE`, id).Scan(&from)
	if errors.Is(err, pgx.ErrNoRows) {
		return it, ErrNotFound
	}
	if err != nil {
		return it, fmt.Errorf("lock truck: %w", err)
	}
	if !validTransition(from, status) {
		return it, ErrInvalidTransition
	}

	q := `UPDATE trucks SET status = $1, updated_at = NOW() WHERE id = $2 RETURNING id, name, type, status, location, driver_id, created_at, updated_at`
	if err := tx.QueryRow(ctx, q, status, id).Scan(&it.ID, &it.Name, &it.Type, &it.Status, &it.Location, &it.DriverID, &it.CreatedAt, &it.UpdatedAt); err != nil {
		return it, fmt.Errorf("update status: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return it, fmt.Errorf("commit: %w", err)
	}
	return it, nil
}

// SetDriver assigns the truck to a driver, or to none. A retired truck keeps
// what it had. Past inspections are not touched.
func (r *Repo) SetDriver(ctx context.Context, id uuid.UUID, driverID *uuid.UUID) (Item, error) {
	var it Item
	err := r.pool.QueryRow(ctx, `
		UPDATE trucks SET driver_id = $2, updated_at = NOW()
		WHERE id = $1 AND status <> 'retired'
		RETURNING id, name, type, status, location, driver_id, created_at, updated_at`, id, driverID).
		Scan(&it.ID, &it.Name, &it.Type, &it.Status, &it.Location, &it.DriverID, &it.CreatedAt, &it.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// Retired is final, so this read cannot race back.
		if _, err := r.Get(ctx, id); err != nil {
			return Item{}, err
		}
		return Item{}, ErrRetired
	}
	return it, err
}

type Service struct {
	repo *Repo
	pub  *events.Publisher
}

// WithPublisher sets where defect reports are announced.
func (s *Service) WithPublisher(pub *events.Publisher) *Service {
	s.pub = pub
	return s
}

func NewService(repo *Repo) *Service {
	return &Service{repo: repo}
}

func (s *Service) Create(ctx context.Context, in CreateInput) (Item, error) {
	it := Item{
		ID:        uuid.New(),
		Name:      in.Name,
		Type:      in.Type,
		Status:    in.Status,
		Location:  in.Location,
		DriverID:  in.DriverID,
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := s.repo.Create(ctx, it); err != nil {
		return Item{}, fmt.Errorf("create truck: %w", err)
	}
	return it, nil
}

func (s *Service) List(ctx context.Context) ([]Item, error) {
	return s.repo.List(ctx)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Item, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) UpdateStatus(ctx context.Context, id uuid.UUID, status string) (Item, error) {
	return s.repo.UpdateStatus(ctx, id, status)
}

func (s *Service) SetDriver(ctx context.Context, id uuid.UUID, driverID *uuid.UUID) (Item, error) {
	return s.repo.SetDriver(ctx, id, driverID)
}
