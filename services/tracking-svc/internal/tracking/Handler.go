package tracking

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

type Handler struct {
	svc *Service
	log *slog.Logger
	eta *Estimator
}

func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log, eta: NewEstimator("")}
}

// Register wires the tracking routes with per-route RBAC, mirroring the
// other services. The gateway only authenticates — every role decision
// is made here:
//
//   - ping:      drivers + staff; a driver's identity is pinned to
//     claims.sub AND the job must be assigned to them (via the
//     tracking_job_access projection), so a driver can't write GPS
//     rows or fire geofence automation against someone else's job
//   - live:      staff only — the admin LiveMap is its sole consumer,
//     and it exposes every driver's position
//   - history:   staff, or the driver/customer who owns the job
//     (ownership resolved via the tracking_job_access projection)
//   - geofences: staff only — they drive downstream automation
func (h *Handler) Register(mux *http.ServeMux, mw func(http.Handler) http.Handler) {
	wrap := func(roles []string, fn http.HandlerFunc) http.Handler {
		var handler http.Handler = roleGuard(roles, fn)
		if mw != nil {
			handler = mw(handler)
		}
		return handler
	}
	mux.Handle("POST /tracking/ping", wrap([]string{"driver", "dispatcher", "admin"}, h.HandlePing))
	mux.Handle("GET /tracking/history/{id}", wrap([]string{"admin", "dispatcher", "driver", "customer"}, h.HandleHistory))
	mux.Handle("GET /tracking/eta/{id}", wrap([]string{"admin", "dispatcher", "driver", "customer"}, h.HandleETA))
	mux.Handle("GET /tracking/live", wrap([]string{"admin", "dispatcher"}, h.HandleLive))
	mux.Handle("POST /tracking/geofences", wrap([]string{"admin", "dispatcher"}, h.HandleCreateZone))
	mux.Handle("GET /tracking/geofences", wrap([]string{"admin", "dispatcher"}, h.HandleListZones))
	mux.Handle("DELETE /tracking/geofences/{id}", wrap([]string{"admin", "dispatcher"}, h.HandleDeleteZone))
}

func roleGuard(roles []string, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, _ := auth.ClaimsFromContext(r.Context())
		if c == nil {
			fn(w, r)
			return
		}
		for _, role := range roles {
			if auth.HasRole(c, role) {
				fn(w, r)
				return
			}
		}
		http.Error(w, "forbidden", http.StatusForbidden)
	}
}

type PingRequest struct {
	JobID    string `json:"job_id"`
	DriverID string `json:"driver_id,omitempty"` // ignored when claims are present (server overrides)
	// Pointers, so a missing position is not read as 0,0.
	Latitude  *float64  `json:"latitude"`
	Longitude *float64  `json:"longitude"`
	Accuracy  float64   `json:"accuracy"`
	Heading   float64   `json:"heading"`
	Speed     float64   `json:"speed"`
	PingedAt  time.Time `json:"pinged_at"`
}

// position returns the ping's coordinates, and whether both were sent and are
// on the globe.
func (r PingRequest) position() (lat, lng float64, ok bool) {
	if r.Latitude == nil || r.Longitude == nil {
		return 0, 0, false
	}
	lat, lng = *r.Latitude, *r.Longitude
	return lat, lng, lat >= -90 && lat <= 90 && lng >= -180 && lng <= 180
}

func (h *Handler) HandlePing(w http.ResponseWriter, r *http.Request) {
	var req PingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	// Driver ID resolution:
	//  - If auth is enabled, the subject claim is authoritative (the body cannot lie).
	//  - If auth is disabled (dev), trust the body.
	driverID := req.DriverID
	if claims, ok := auth.ClaimsFromContext(r.Context()); ok && claims != nil {
		driverID = claims.Subject
	}

	if req.JobID == "" {
		http.Error(w, "missing job_id", http.StatusBadRequest)
		return
	}
	if driverID == "" {
		http.Error(w, "missing driver_id (no auth claim and no body field)", http.StatusBadRequest)
		return
	}

	lat, lng, ok := req.position()
	if !ok {
		http.Error(w, "missing or invalid latitude or longitude", http.StatusBadRequest)
		return
	}

	// Drivers may only ping jobs assigned to them: pings write the
	// job's GPS trail and can fire geofence automation, so a foreign
	// job must read as "not found" — same projection and semantics as
	// the history read path. Staff bypass (simulators, fix-ups).
	if claims, ok := auth.ClaimsFromContext(r.Context()); ok && claims != nil &&
		auth.HasRole(claims, "driver") &&
		!auth.HasRole(claims, "dispatcher") && !auth.HasRole(claims, "admin") {
		jid, err := uuid.Parse(req.JobID)
		if err != nil {
			http.Error(w, "invalid job id", http.StatusBadRequest)
			return
		}
		sub, err := uuid.Parse(claims.Subject)
		if err != nil {
			http.Error(w, "claim invalid", http.StatusForbidden)
			return
		}
		access, err := h.svc.GetJobAccess(r.Context(), jid)
		if errors.Is(err, ErrJobAccessNotFound) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err != nil {
			h.log.ErrorContext(r.Context(), "ping job access lookup", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if access.DriverID == nil || *access.DriverID != sub {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}
	if req.PingedAt.IsZero() {
		req.PingedAt = time.Now()
	}

	loc := Location{
		JobID:     req.JobID,
		DriverID:  driverID,
		Latitude:  lat,
		Longitude: lng,
		Accuracy:  req.Accuracy,
		Heading:   req.Heading,
		Speed:     req.Speed,
		PingedAt:  req.PingedAt,
	}

	if err := h.svc.Ping(r.Context(), loc); err != nil {
		h.log.ErrorContext(r.Context(), "tracking ping", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
}

// callerOwnsJob resolves whether a non-staff caller may read jobID's
// trail via the tracking_job_access projection. Foreign and unknown
// jobs both read as "not found" so job IDs can't be probed.
func (h *Handler) callerOwnsJob(w http.ResponseWriter, r *http.Request, c *auth.Claims, jobID string) bool {
	jid, err := uuid.Parse(jobID)
	if err != nil {
		http.Error(w, "invalid job id", http.StatusBadRequest)
		return false
	}
	sub, err := uuid.Parse(c.Subject)
	if err != nil {
		http.Error(w, "claim invalid", http.StatusForbidden)
		return false
	}
	access, err := h.svc.GetJobAccess(r.Context(), jid)
	if errors.Is(err, ErrJobAccessNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return false
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "job access lookup", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return false
	}
	if auth.HasRole(c, "driver") && access.DriverID != nil && *access.DriverID == sub {
		return true
	}
	if auth.HasRole(c, "customer") && access.CustomerID != nil && *access.CustomerID == sub {
		return true
	}
	http.Error(w, "not found", http.StatusNotFound)
	return false
}

func (h *Handler) HandleHistory(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	if jobID == "" {
		http.Error(w, "missing job_id", http.StatusBadRequest)
		return
	}

	c, _ := auth.ClaimsFromContext(r.Context())
	if c != nil && !auth.HasRole(c, "dispatcher") && !auth.HasRole(c, "admin") {
		if !h.callerOwnsJob(w, r, c, jobID) {
			return
		}
	}

	locs, err := h.svc.GetJobHistory(r.Context(), jobID)
	if err != nil {
		h.log.ErrorContext(r.Context(), "job history", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(locs); err != nil {
		h.log.ErrorContext(r.Context(), "encode history", "err", err)
	}
}

func (h *Handler) HandleLive(w http.ResponseWriter, r *http.Request) {
	locs, err := h.svc.GetLatestLocations(r.Context())
	if err != nil {
		h.log.ErrorContext(r.Context(), "latest locations", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(locs); err != nil {
		h.log.ErrorContext(r.Context(), "encode live", "err", err)
	}
}

func (h *Handler) HandleCreateZone(w http.ResponseWriter, r *http.Request) {
	var in ZoneInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	z, err := h.svc.CreateZone(r.Context(), in)
	if err != nil {
		// Every failure path here is caller-fault (missing fields or
		// invalid GeoJSON); PostGIS ST_GeomFromGeoJSON surfaces its
		// own message via the wrap chain so the admin UI can render
		// it directly.
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(z)
}

func (h *Handler) HandleListZones(w http.ResponseWriter, r *http.Request) {
	zones, err := h.svc.ListZones(r.Context())
	if err != nil {
		h.log.ErrorContext(r.Context(), "list zones", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"zones": zones})
}

func (h *Handler) HandleDeleteZone(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if err := h.svc.DeleteZone(r.Context(), id); err != nil {
		if errors.Is(err, ErrZoneNotFound) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		h.log.ErrorContext(r.Context(), "delete zone", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
