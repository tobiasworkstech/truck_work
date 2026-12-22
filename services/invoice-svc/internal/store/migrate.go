package store

import (
	"context"
	"embed"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tobiasworkstech/truck_work/pkg/migrate"
)

//go:embed migrations/*.sql
var MigrationsFS embed.FS

func RunMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	return migrate.Run(ctx, pool, MigrationsFS, "migrations")
}
