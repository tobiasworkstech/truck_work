package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Business metrics (OPS-18). The counts are read on a timer, never per request,
// and carry no id labels. Every replica reports the same numbers.

const (
	metricsEvery = 30 * time.Second
	// A job is late when its pickup time is this long past and the driver has
	// not arrived.
	lateAfter = 15 * time.Minute
	// Completed jobs older than this are no longer chased for a missing
	// invoice or payout.
	unbilledWindow = 30 * 24 * time.Hour
)

var allStatuses = []Status{StatusPending, StatusAssigned, StatusOffered, StatusAccepted, StatusRejected,
	StatusEnRoute, StatusOnSite, StatusEnRouteDropoff, StatusCompleted, StatusCancelled}

type Metrics struct {
	byStatus                      *prometheus.GaugeVec
	late, incidents, noInv, noPay prometheus.Gauge
	offerAccept                   prometheus.Histogram
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	gauge := func(name, help string) prometheus.Gauge {
		g := prometheus.NewGauge(prometheus.GaugeOpts{Namespace: "truckwork", Name: name, Help: help})
		reg.MustRegister(g)
		return g
	}
	m := &Metrics{
		byStatus: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "truckwork", Name: "jobs", Help: "Jobs by status.",
		}, []string{"status"}),
		late:      gauge("jobs_late", "Jobs whose pickup is over 15 minutes late."),
		incidents: gauge("incidents_open", "Problems reported from the road and not resolved."),
		noInv:     gauge("completed_jobs_without_invoice", "Jobs completed in the last 30 days with no invoice."),
		noPay:     gauge("completed_jobs_without_payout", "Jobs completed in the last 30 days with no payout."),
		offerAccept: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: "truckwork", Name: "offer_accept_seconds", Help: "Time from a job offer to its acceptance.",
			Buckets: []float64{15, 30, 60, 120, 300, 600, 900, 1800, 3600, 14400},
		}),
	}
	reg.MustRegister(m.byStatus, m.offerAccept)
	return m
}

// WithMetrics makes the service observe how long offers take to be accepted.
func (s *Service) WithMetrics(m *Metrics) *Service {
	s.metrics = m
	return s
}

func (s *Service) observeAccept(offeredAt *time.Time) {
	if s.metrics != nil && offeredAt != nil {
		s.metrics.offerAccept.Observe(max(time.Since(*offeredAt).Seconds(), 0))
	}
}

// Collect reads every count once.
func (r *Repo) Collect(ctx context.Context, m *Metrics) error {
	rows, err := r.pool.Query(ctx, `SELECT status, count(*) FROM jobs GROUP BY status`)
	if err != nil {
		return fmt.Errorf("jobs by status: %w", err)
	}
	counts := map[Status]float64{}
	for rows.Next() {
		var st Status
		var n float64
		if err := rows.Scan(&st, &n); err != nil {
			rows.Close()
			return err
		}
		counts[st] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, st := range allStatuses {
		m.byStatus.WithLabelValues(string(st)).Set(counts[st])
	}
	// Invoices and payouts live in the shared database, in tables their own
	// services create; until they have, those two counts are left unset.
	for _, q := range []struct {
		g    prometheus.Gauge
		sql  string
		args []any
	}{
		{m.late, `SELECT count(*) FROM jobs
			WHERE status IN ('pending','offered','assigned','rejected','accepted','en_route') AND scheduled_at < $1`,
			[]any{time.Now().Add(-lateAfter)}},
		{m.incidents, `SELECT count(*) FROM job_incidents WHERE status = 'open'`, nil},
		{m.noInv, `SELECT count(*) FROM jobs j WHERE j.status = 'completed' AND j.updated_at > $1
			AND NOT EXISTS (SELECT 1 FROM invoices i WHERE i.job_id = j.id)`,
			[]any{time.Now().Add(-unbilledWindow)}},
		{m.noPay, `SELECT count(*) FROM jobs j WHERE j.status = 'completed' AND j.updated_at > $1
			AND NOT EXISTS (SELECT 1 FROM payouts p WHERE p.job_id = j.id)`,
			[]any{time.Now().Add(-unbilledWindow)}},
	} {
		var n float64
		if err := r.pool.QueryRow(ctx, q.sql, q.args...).Scan(&n); err != nil {
			return fmt.Errorf("business metric: %w", err)
		}
		q.g.Set(n)
	}
	return nil
}

// RunMetrics refreshes the counts until ctx ends.
func (s *Service) RunMetrics(ctx context.Context, m *Metrics, log *slog.Logger) {
	t := time.NewTicker(metricsEvery)
	defer t.Stop()
	for {
		if err := s.repo.Collect(ctx, m); err != nil && ctx.Err() == nil {
			log.WarnContext(ctx, "business metrics", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
