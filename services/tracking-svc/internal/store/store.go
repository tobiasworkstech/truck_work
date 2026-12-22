package store

import (
	"context"
	"embed"

	"github.com/tobiasworkstech/truck_work/pkg/migrate"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return migrate.Run(ctx, pool, migrationsFS, "migrations")
}
