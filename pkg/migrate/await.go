package migrate

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// awaitLimit bounds Await, so a missing service ends in an error and not a hang.
const awaitLimit = 2 * time.Minute

// Await holds a service back while its migration `version` is still to be
// applied and readySQL (a query for one boolean) is false. It is for migrations
// that read tables another service creates in the shared database: call it
// before Run, so that no lock is held while waiting.
func Await(ctx context.Context, pool *pgxpool.Pool, version, readySQL string) error {
	ctx, cancel := context.WithTimeout(ctx, awaitLimit)
	defer cancel()
	for waiting := false; ; waiting = true {
		var history, applied, ready bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&history); err != nil {
			return fmt.Errorf("await %s: %w", version, err)
		}
		if history {
			if err := pool.QueryRow(ctx,
				`SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version,
			).Scan(&applied); err != nil {
				return fmt.Errorf("await %s: %w", version, err)
			}
		}
		if applied {
			return nil
		}
		if err := pool.QueryRow(ctx, readySQL).Scan(&ready); err != nil {
			return fmt.Errorf("await %s: %w", version, err)
		}
		if ready {
			return nil
		}
		if !waiting {
			slog.Info("waiting for another service's tables before migrating", "migration", version)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("await %s: another service's tables are still missing: %w", version, ctx.Err())
		case <-time.After(time.Second):
		}
	}
}
