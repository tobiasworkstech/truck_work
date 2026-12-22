package store

import (
	"context"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tobiasworkstech/truck_work/pkg/migrate"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Migrate runs schema migrations against the database.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if err := migrate.Run(ctx, pool, migrationFS, "migrations"); err != nil {
		return fmt.Errorf("inventory migrations: %w", err)
	}
	return nil
}
