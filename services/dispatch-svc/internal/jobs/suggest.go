package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

// positionMaxAge is how old a driver's last position may be and still count.
const positionMaxAge = 30 * time.Minute

// SuggestedDriver is one candidate for a job; the dispatcher decides.
type SuggestedDriver struct {
	DriverID       uuid.UUID  `json:"driver_id"`
	Name           string     `json:"name"`
	OnDuty         bool       `json:"on_duty"`
	ActiveJobs     int        `json:"active_jobs"`
	DistanceMeters *float64   `json:"distance_meters,omitempty"`
	PositionAt     *time.Time `json:"position_at,omitempty"`
}

// rankDrivers orders drivers on duty first, then by fewer active jobs, then by
// distance; a known distance beats an unknown one.
func rankDrivers(ds []SuggestedDriver) {
	dist := func(d SuggestedDriver) float64 {
		if d.DistanceMeters == nil {
			return math.MaxFloat64
		}
		return *d.DistanceMeters
	}
	duty := func(d SuggestedDriver) int {
		if d.OnDuty {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(ds, func(a, b SuggestedDriver) int {
		return cmp.Or(
			cmp.Compare(duty(a), duty(b)),
			cmp.Compare(a.ActiveJobs, b.ActiveJobs),
			cmp.Compare(dist(a), dist(b)),
			cmp.Compare(a.Name, b.Name),
		)
	})
}

// metersBetween is the great-circle distance.
func metersBetween(lat1, lng1, lat2, lng2 float64) float64 {
	const radius = 6371000.0
	rad := math.Pi / 180
	a := math.Pow(math.Sin((lat2-lat1)*rad/2), 2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Pow(math.Sin((lng2-lng1)*rad/2), 2)
	return 2 * radius * math.Asin(math.Sqrt(a))
}

// SuggestedDrivers ranks every driver for the job.
func (s *Service) SuggestedDrivers(ctx context.Context, j Job) ([]SuggestedDriver, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT d.id, d.name, d.on_duty,
			(SELECT count(*) FROM jobs x WHERE x.driver_id = d.id AND x.id <> $1
			   AND x.status IN ('accepted','en_route','on_site','en_route_dropoff')),
			p.lat, p.lng, p.at
		FROM drivers d
		LEFT JOIN driver_last_position p ON p.driver_id = d.id
		  AND p.at > now() - $2::float8 * interval '1 second'
	`, j.ID, positionMaxAge.Seconds())
	if err != nil {
		return nil, fmt.Errorf("suggested drivers: %w", err)
	}
	defer rows.Close()
	out := []SuggestedDriver{}
	for rows.Next() {
		var d SuggestedDriver
		var lat, lng *float64
		if err := rows.Scan(&d.DriverID, &d.Name, &d.OnDuty, &d.ActiveJobs, &lat, &lng, &d.PositionAt); err != nil {
			return nil, fmt.Errorf("scan suggested driver: %w", err)
		}
		if lat != nil && lng != nil && j.PickupLat != nil && j.PickupLng != nil {
			m := math.Round(metersBetween(*lat, *lng, *j.PickupLat, *j.PickupLng))
			d.DistanceMeters = &m
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rankDrivers(out)
	return out, nil
}

// SavePosition keeps a driver's newest position. A time in the future counts
// as now, so a wrong device clock cannot pin a position.
func (r *Repo) SavePosition(ctx context.Context, driverID uuid.UUID, lat, lng float64, at time.Time) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO driver_last_position (driver_id, lat, lng, at)
		VALUES ($1, $2, $3, LEAST($4, now()))
		ON CONFLICT (driver_id) DO UPDATE SET lat = EXCLUDED.lat, lng = EXCLUDED.lng, at = EXCLUDED.at
		WHERE EXCLUDED.at >= driver_last_position.at
	`, driverID, lat, lng, at)
	if err != nil {
		return fmt.Errorf("save position: %w", err)
	}
	return nil
}

// ApplyPing records the position in a tracking.pinged envelope. An envelope
// that can never be applied is dropped rather than retried.
func (r *Repo) ApplyPing(ctx context.Context, data []byte) error {
	var env events.Envelope
	var e events.TrackingPinged
	if err := json.Unmarshal(data, &env); err != nil {
		return nil
	}
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return nil
	}
	id, err := uuid.Parse(e.DriverID)
	if err != nil || e.PingedAt.IsZero() ||
		math.Abs(e.Latitude) > 90 || math.Abs(e.Longitude) > 180 {
		return nil
	}
	return r.SavePosition(ctx, id, e.Latitude, e.Longitude, e.PingedAt)
}

// ConsumePositions projects tracking.pinged into driver_last_position until ctx
// is cancelled.
func ConsumePositions(ctx context.Context, js jetstream.JetStream, repo *Repo, log *slog.Logger) error {
	cons, err := js.CreateOrUpdateConsumer(ctx, events.StreamTracking, jetstream.ConsumerConfig{
		Durable:       "dispatch-tracking-pinged",
		FilterSubject: events.SubjectTrackingPinged,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       30 * time.Second,
		MaxAckPending: 256,
	})
	if err != nil {
		return fmt.Errorf("positions consumer: %w", err)
	}
	cc, err := cons.Consume(func(msg jetstream.Msg) {
		if err := repo.ApplyPing(ctx, msg.Data()); err != nil {
			log.Error("apply tracking.pinged", "err", err)
			_ = msg.NakWithDelay(5 * time.Second)
			return
		}
		_ = msg.Ack()
	})
	if err != nil {
		return fmt.Errorf("consume positions: %w", err)
	}
	go func() {
		<-ctx.Done()
		cc.Stop()
	}()
	return nil
}
