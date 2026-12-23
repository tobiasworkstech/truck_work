//go:build integration

package invoice

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
	"github.com/tobiasworkstech/truck_work/services/invoice-svc/internal/store"
)

// A transfer for a record that does not exist is looked up again while Apply's
// transaction is open; that must not need a second connection.
func TestIntegrationApplyUnknownRecordOnOneConnection(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set; skipping integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.RunMigrations(ctx, pool); err != nil {
		t.Fatal(err)
	}
	pub := events.NewPublisher(nil, pool, "invoice-svc")
	rec := audit.NewRecorder("invoice-svc")
	svc := NewService(NewRepo(pool), pool, pub, rec)
	opt := PaymentOptions(payments.Config{})
	eng := payments.NewEngine(opt, pool, nil, NewPaymentSubject(svc), pub, rec,
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	err = eng.Apply(ctx, "", payments.Transfer{ID: "trf_unknown", State: payments.TransferSettled,
		Reference: payments.Reference(opt.Kind, uuid.New(), uuid.New())})
	if err != nil {
		t.Fatalf("apply = %v", err)
	}
}
