//go:build integration

package migrate

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAwaitHoldsUntilReady(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	if _, err := pool.Exec(ctx, `DROP TABLE IF EXISTS await_probe`); err != nil {
		t.Fatal(err)
	}
	ready := `SELECT to_regclass('await_probe') IS NOT NULL`

	short, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if err := Await(short, pool, "0000_await_test.sql", ready); err == nil {
		t.Fatal("returned before the table existed")
	}

	done := make(chan error, 1)
	go func() { done <- Await(ctx, pool, "0000_await_test.sql", ready) }()
	time.Sleep(200 * time.Millisecond)
	if _, err := pool.Exec(ctx, `CREATE TABLE await_probe ()`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DROP TABLE await_probe`) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting after the table appeared")
	}
}
