package payments

import (
	"context"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const metricsEvery = 30 * time.Second

// RunMetrics keeps the gauges of this kind of payment up to date until ctx
// ends. It reads on a timer, never per request, and runs without a provider
// too, so that attempts made earlier are still counted.
func (e *Engine) RunMetrics(ctx context.Context, reg prometheus.Registerer) {
	labels := prometheus.Labels{"kind": e.opt.Kind}
	byState := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "truckwork", Name: "payments", Help: "Payment attempts by kind and state.", ConstLabels: labels,
	}, []string{"state"})
	oldest := prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: "truckwork", Name: "payments_oldest_processing_seconds",
		Help: "Age of the oldest payment still processing, 0 if none.", ConstLabels: labels,
	})
	reg.MustRegister(byState, oldest)
	t := time.NewTicker(metricsEvery)
	defer t.Stop()
	for {
		counts, age, err := e.Stats(ctx)
		if err != nil {
			if ctx.Err() == nil {
				e.log.WarnContext(ctx, "payment metrics", "kind", e.opt.Kind, "err", err)
			}
		} else {
			for state, n := range counts {
				byState.WithLabelValues(state).Set(float64(n))
			}
			oldest.Set(age.Seconds())
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Stats counts the attempts in every state and gives the age of the oldest one
// still processing.
func (e *Engine) Stats(ctx context.Context) (map[string]int64, time.Duration, error) {
	counts := map[string]int64{StateProcessing: 0, StateSettled: 0, StateFailed: 0, StateReturned: 0}
	rows, err := e.pool.Query(ctx, `SELECT state, count(*),
		COALESCE(EXTRACT(EPOCH FROM clock_timestamp() - min(created_at)), 0)::float8
		FROM `+e.opt.Table+` GROUP BY state`)
	if err != nil {
		return nil, 0, fmt.Errorf("payment stats: %w", err)
	}
	defer rows.Close()
	var oldest time.Duration
	for rows.Next() {
		var state string
		var n int64
		var age float64
		if err := rows.Scan(&state, &n, &age); err != nil {
			return nil, 0, fmt.Errorf("payment stats: %w", err)
		}
		counts[state] = n
		if state == StateProcessing {
			oldest = time.Duration(age * float64(time.Second))
		}
	}
	return counts, oldest, rows.Err()
}
