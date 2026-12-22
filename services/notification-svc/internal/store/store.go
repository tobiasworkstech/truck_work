package store

import (
	"context"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tobiasworkstech/truck_work/pkg/migrate"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

type Store struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func RunMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	return migrate.Run(ctx, pool, migrationsFS, "migrations")
}

// LogNotification appends an audit row for the delivery. eventID is
// the originating CloudEvents envelope ID — when present, the partial
// UNIQUE index on (event_id, channel) plus ON CONFLICT DO NOTHING
// short-circuits NATS redeliveries at the storage layer. eventID ""
// is allowed for paths without an event source (none today, kept for
// flexibility).
func (s *Store) LogNotification(ctx context.Context, eventID, channel, recipientID, subject, body string) error {
	var evID any
	if eventID != "" {
		evID = eventID
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO notification_log (event_id, channel, recipient_id, subject, body)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (event_id, channel) WHERE event_id IS NOT NULL DO NOTHING
	`, evID, channel, recipientID, subject, body)
	if err != nil {
		return fmt.Errorf("log notification: %w", err)
	}
	return nil
}
