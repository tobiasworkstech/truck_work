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
	// 0005 fills jobs already under way from dispatch-svc's job_events. When
	// upgrading a shared database, let dispatch-svc create it first.
	if err := migrate.Await(ctx, pool, "0005_tracking_eta.sql",
		`SELECT to_regclass('jobs') IS NULL OR to_regclass('tracking_job_access') IS NULL
		     OR to_regclass('job_events') IS NOT NULL`); err != nil {
		return err
	}
	return migrate.Run(ctx, pool, migrationsFS, "migrations")
}
