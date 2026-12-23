package tracking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

const (
	// Without a routing service a road is taken to be 1.3 times the straight
	// line, driven at 45 km/h.
	roadFactor     = 1.3
	estimateMPS    = 45_000.0 / 3600
	etaCacheFor    = 30 * time.Second
	routingTimeout = 2 * time.Second
	staleAfter     = 5 * time.Minute
	earthRadius    = 6371000.0
)

// ETA is when the driver is expected at the next stop.
type ETA struct {
	JobID            uuid.UUID `json:"job_id"`
	Target           string    `json:"target"` // pickup or dropoff
	ETAAt            time.Time `json:"eta_at"`
	RemainingMeters  int       `json:"remaining_meters"`
	RemainingSeconds int       `json:"remaining_seconds"`
	Source           string    `json:"source"` // osrm or estimate
	PositionAt       time.Time `json:"position_at"`
	Stale            bool      `json:"stale"`
}

// target is where a job under way is heading; ok is false when it is not on
// the road or the place has no coordinates.
func target(a JobAccess) (name string, lat, lng float64, ok bool) {
	var p, q *float64
	switch a.Status {
	case "en_route":
		name, p, q = "pickup", a.PickupLat, a.PickupLng
	case "en_route_dropoff":
		name, p, q = "dropoff", a.DropoffLat, a.DropoffLng
	}
	if p == nil || q == nil {
		return "", 0, 0, false
	}
	return name, *p, *q, true
}

// straightLine estimates a drive from the great-circle distance.
func straightLine(lat1, lng1, lat2, lng2 float64) (meters, seconds float64) {
	rad := math.Pi / 180
	h := math.Pow(math.Sin((lat2-lat1)*rad/2), 2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Pow(math.Sin((lng2-lng1)*rad/2), 2)
	meters = 2 * earthRadius * math.Asin(math.Sqrt(h)) * roadFactor
	return meters, meters / estimateMPS
}

type etaEntry struct {
	eta     ETA
	expires time.Time
}

// Estimator computes arrival estimates and keeps each for 30 s.
type Estimator struct {
	osrm string
	http *http.Client
	mu   sync.Mutex
	// keyed by job, driver and target, so a reassignment or the next leg is
	// never answered from the last one
	cache map[string]etaEntry
}

// NewEstimator uses the OSRM service at base, or only the straight-line
// estimate when base is empty.
func NewEstimator(base string) *Estimator {
	return &Estimator{
		osrm:  strings.TrimRight(base, "/"),
		http:  &http.Client{Timeout: routingTimeout},
		cache: map[string]etaEntry{},
	}
}

func (e *Estimator) cached(key string, now time.Time) (ETA, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.cache[key]
	if !ok || now.After(c.expires) {
		return ETA{}, false
	}
	return c.eta, true
}

func (e *Estimator) keep(key string, eta ETA, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.cache) >= 10_000 {
		for k, v := range e.cache {
			if now.After(v.expires) {
				delete(e.cache, k)
			}
		}
	}
	e.cache[key] = etaEntry{eta: eta, expires: now.Add(etaCacheFor)}
}

// drive is the distance and time between two points. Any routing failure falls
// back to the estimate.
func (e *Estimator) drive(ctx context.Context, lat1, lng1, lat2, lng2 float64) (meters, seconds float64, source string) {
	if e.osrm != "" {
		if m, s, err := e.route(ctx, lat1, lng1, lat2, lng2); err == nil {
			return m, s, "osrm"
		}
	}
	m, s := straightLine(lat1, lng1, lat2, lng2)
	return m, s, "estimate"
}

func (e *Estimator) route(ctx context.Context, lat1, lng1, lat2, lng2 float64) (float64, float64, error) {
	url := fmt.Sprintf("%s/route/v1/driving/%.6f,%.6f;%.6f,%.6f?overview=false&steps=false&alternatives=false",
		e.osrm, lng1, lat1, lng2, lat2)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, 0, err
	}
	res, err := e.http.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer res.Body.Close()
	var body struct {
		Code   string `json:"code"`
		Routes []struct {
			Distance float64 `json:"distance"`
			Duration float64 `json:"duration"`
		} `json:"routes"`
	}
	if res.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("routing status %d", res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return 0, 0, err
	}
	if body.Code != "Ok" || len(body.Routes) == 0 {
		return 0, 0, fmt.Errorf("routing code %q", body.Code)
	}
	return body.Routes[0].Distance, body.Routes[0].Duration, nil
}

// WithEstimator sets how arrival estimates are computed.
func (h *Handler) WithEstimator(e *Estimator) *Handler {
	h.eta = e
	return h
}

// HandleETA answers for the job's customer, its driver and staff. It is 404
// whenever there is nothing to show.
func (h *Handler) HandleETA(w http.ResponseWriter, r *http.Request) {
	jobID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid job id", http.StatusBadRequest)
		return
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	if c != nil && !auth.HasRole(c, "dispatcher") && !auth.HasRole(c, "admin") {
		if !h.callerOwnsJob(w, r, c, jobID.String()) {
			return
		}
	}
	eta, found, err := h.svc.ETA(r.Context(), h.eta, jobID, time.Now().UTC())
	if err != nil {
		h.log.ErrorContext(r.Context(), "arrival estimate", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "no estimate", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(eta)
}

// ETA estimates the arrival of a job under way from its driver's last
// position.
func (s *Service) ETA(ctx context.Context, e *Estimator, jobID uuid.UUID, now time.Time) (ETA, bool, error) {
	a, err := s.repo.GetJobAccess(ctx, jobID)
	if errors.Is(err, ErrJobAccessNotFound) {
		return ETA{}, false, nil
	}
	if err != nil {
		return ETA{}, false, err
	}
	name, toLat, toLng, ok := target(a)
	if !ok || a.DriverID == nil {
		return ETA{}, false, nil
	}
	key := jobID.String() + a.DriverID.String() + name
	eta, hit := e.cached(key, now)
	if !hit {
		lat, lng, at, found, err := s.repo.LastPosition(ctx, jobID, *a.DriverID)
		if err != nil || !found {
			return ETA{}, false, err
		}
		meters, seconds, source := e.drive(ctx, lat, lng, toLat, toLng)
		eta = ETA{
			JobID: jobID, Target: name, Source: source, PositionAt: at.UTC(),
			ETAAt:            now.Add(time.Duration(seconds) * time.Second).Truncate(time.Second),
			RemainingMeters:  int(math.Round(meters)),
			RemainingSeconds: int(math.Round(seconds)),
		}
		e.keep(key, eta, now)
	}
	eta.Stale = now.Sub(eta.PositionAt) > staleAfter
	return eta, true, nil
}
