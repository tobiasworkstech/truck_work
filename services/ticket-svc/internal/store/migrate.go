package store

import (
	"context"
	"embed"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/migrate"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	// 0003 reads dispatch-svc's jobs, which a fresh database does not have yet.
	if err := migrate.Await(ctx, pool, "0003_ticket_customer.sql",
		`SELECT to_regclass('jobs') IS NOT NULL`); err != nil {
		return err
	}
	return migrate.Run(ctx, pool, migrationsFS, "migrations")
}
