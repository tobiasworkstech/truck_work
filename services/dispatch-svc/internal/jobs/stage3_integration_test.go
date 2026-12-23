//go:build integration

package jobs

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestIntegrationBusinessMetrics(t *testing.T) {
	repo, ctx := newRepo(t)
	// The invoice and payout tables belong to their own services; run their
	// integration tests first to have them.
	var ready bool
	if err := repo.pool.QueryRow(ctx, `SELECT to_regclass('invoices') IS NOT NULL AND to_regclass('payouts') IS NOT NULL`).Scan(&ready); err != nil {
		t.Fatal(err)
	}
	if !ready {
		t.Skip("invoices and payouts tables are not there")
	}
	m := NewMetrics(prometheus.NewRegistry())
	read := func() (late, noInv, noPay float64) {
		if err := repo.Collect(ctx, m); err != nil {
			t.Fatal(err)
		}
		return testutil.ToFloat64(m.late), testutil.ToFloat64(m.noInv), testutil.ToFloat64(m.noPay)
	}
	late, noInv, noPay := read()
	customer := seedCustomer(t, repo, ctx)
	for _, row := range []struct {
		status string
		at     time.Time
	}{{"accepted", time.Now().Add(-time.Hour)}, {"accepted", time.Now().Add(time.Hour)}, {"completed", time.Now()}} {
		if _, err := repo.pool.Exec(ctx, `INSERT INTO jobs (id, customer_id, pickup, dropoff, scheduled_at, status)
			VALUES ($1, $2, 'a', 'b', $3, $4)`, uuid.New(), customer, row.at, row.status); err != nil {
			t.Fatal(err)
		}
	}
	late2, noInv2, noPay2 := read()
	if late2-late != 1 || noInv2-noInv != 1 || noPay2-noPay != 1 {
		t.Fatalf("deltas = %v %v %v, want 1 each", late2-late, noInv2-noInv, noPay2-noPay)
	}
}
