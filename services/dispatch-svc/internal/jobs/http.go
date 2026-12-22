package jobs

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
)

type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

func (h *Handler) Register(mux *http.ServeMux, mw func(http.Handler) http.Handler) {
	wrap := func(roles []string, fn http.HandlerFunc) http.Handler {
		var handler http.Handler = roleGuard(roles, fn)
		if mw != nil {
			handler = mw(handler)
		}
		return handler
	}
	mux.Handle("GET /jobs", wrap([]string{"dispatcher", "admin", "driver", "customer"}, h.list))
	mux.Handle("POST /jobs", wrap([]string{"dispatcher", "admin"}, h.create))
	mux.Handle("GET /jobs/{id}", wrap([]string{"dispatcher", "admin", "driver", "customer"}, h.get))
	mux.Handle("POST /jobs/{id}/assign", wrap([]string{"dispatcher", "admin"}, h.assign))
	mux.Handle("POST /jobs/{id}/accept", wrap([]string{"driver", "dispatcher", "admin"}, h.accept))
	mux.Handle("POST /jobs/{id}/reject", wrap([]string{"driver", "dispatcher", "admin"}, h.reject))
	mux.Handle("POST /jobs/{id}/status", wrap([]string{"dispatcher", "admin", "driver"}, h.status))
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

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in CreateInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if in.CustomerID == uuid.Nil || in.Pickup == "" || in.Dropoff == "" || in.ScheduledAt.IsZero() {
		http.Error(w, "customer_id, pickup, dropoff, scheduled_at required", http.StatusBadRequest)
		return
	}
	if !validCoord(in.PickupLat, in.PickupLng) || !validCoord(in.DropoffLat, in.DropoffLng) {
		http.Error(w, "coordinates out of range", http.StatusBadRequest)
		return
	}
	j, err := h.svc.Create(r.Context(), in)
	if err != nil {
		h.log.ErrorContext(r.Context(), "create job", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, j)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := ListFilter{
		Status: Status(q.Get("status")),
	}
	if d := q.Get("driver_id"); d != "" {
		id, err := uuid.Parse(d)
		if err != nil {
			http.Error(w, "invalid driver_id", http.StatusBadRequest)
			return
		}
		f.DriverID = &id
	}
	if cid := q.Get("customer_id"); cid != "" {
		id, err := uuid.Parse(cid)
		if err != nil {
			http.Error(w, "invalid customer_id", http.StatusBadRequest)
			return
		}
		f.CustomerID = &id
	}
	if f.Status != "" && !f.Status.Valid() {
		http.Error(w, "invalid status", http.StatusBadRequest)
		return
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	if c != nil {
		isStaff := auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin")
		if !isStaff && auth.HasRole(c, "driver") {
			uid, err := uuid.Parse(c.Subject)
			if err != nil {
				http.Error(w, "driver claim invalid", http.StatusForbidden)
				return
			}
			f.DriverID = &uid
		}
		if !isStaff && auth.HasRole(c, "customer") && !auth.HasRole(c, "driver") {
			uid, err := uuid.Parse(c.Subject)
			if err != nil {
				http.Error(w, "customer claim invalid", http.StatusForbidden)
				return
			}
			f.CustomerID = &uid
		}
	}
	if cur, err := cursor.Decode(q.Get("cursor")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	} else {
		f.Cursor = cur
	}
	if l := q.Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			f.Limit = n
		}
	}
	page, err := h.svc.List(r.Context(), f)
	if err != nil {
		h.log.ErrorContext(r.Context(), "list jobs", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	resp := map[string]any{"jobs": page.Jobs}
	if next := cursor.Encode(page.Next); next != "" {
		resp["next_cursor"] = next
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	j, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get job", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	if c != nil {
		isStaff := auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin")
		if !isStaff && auth.HasRole(c, "driver") {
			if j.DriverID == nil || j.DriverID.String() != c.Subject {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
		}
		if !isStaff && auth.HasRole(c, "customer") && !auth.HasRole(c, "driver") {
			if j.CustomerID.String() != c.Subject {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, j)
}

func (h *Handler) assign(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var body struct {
		DriverID uuid.UUID `json:"driver_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.DriverID == uuid.Nil {
		http.Error(w, "driver_id required", http.StatusBadRequest)
		return
	}
	j, err := h.svc.Assign(r.Context(), id, body.DriverID)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if errors.Is(err, ErrInvalidTransition) {
		http.Error(w, "job cannot be offered from its current status", http.StatusConflict)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "assign job", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (h *Handler) accept(w http.ResponseWriter, r *http.Request) {
	h.offerDecision(w, r, true)
}

func (h *Handler) reject(w http.ResponseWriter, r *http.Request) {
	h.offerDecision(w, r, false)
}

func (h *Handler) offerDecision(w http.ResponseWriter, r *http.Request, accept bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	driverID, ok := actorDriverID(w, r)
	if !ok {
		return
	}
	var j Job
	if accept {
		j, err = h.svc.Accept(r.Context(), id, driverID)
	} else {
		j, err = h.svc.Reject(r.Context(), id, driverID)
	}
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if errors.Is(err, ErrDriverMismatch) {
		http.Error(w, "job is not offered to this driver", http.StatusForbidden)
		return
	}
	if errors.Is(err, ErrInvalidTransition) {
		http.Error(w, "job is not in an offered state", http.StatusConflict)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "job offer decision", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var body struct {
		Status Status `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !body.Status.Valid() {
		http.Error(w, "valid status required", http.StatusBadRequest)
		return
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	if c != nil && auth.HasRole(c, "driver") && !auth.HasRole(c, "dispatcher") && !auth.HasRole(c, "admin") {
		switch body.Status {
		case StatusEnRoute, StatusOnSite, StatusEnRouteDropoff, StatusCompleted:
		default:
			http.Error(w, "drivers can only set en_route, on_site, en_route_dropoff, completed", http.StatusForbidden)
			return
		}
	}
	driverID, ok := actorDriverID(w, r)
	if !ok {
		return
	}
	j, err := h.svc.UpdateStatus(r.Context(), id, body.Status, driverID)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if errors.Is(err, ErrDriverMismatch) {
		http.Error(w, "job is not assigned to this driver", http.StatusForbidden)
		return
	}
	if err != nil {
		if errors.Is(err, ErrInvalidTransition) {
			http.Error(w, "invalid status transition", http.StatusConflict)
			return
		}
		h.log.ErrorContext(r.Context(), "update status", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func validCoord(lat, lng *float64) bool {
	if lat == nil && lng == nil {
		return true
	}
	if lat == nil || lng == nil {
		return false
	}
	return *lat >= -90 && *lat <= 90 && *lng >= -180 && *lng <= 180
}

func actorDriverID(w http.ResponseWriter, r *http.Request) (*uuid.UUID, bool) {
	c, _ := auth.ClaimsFromContext(r.Context())
	if c == nil || auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin") {
		return nil, true
	}
	if auth.HasRole(c, "driver") {
		id, err := uuid.Parse(c.Subject)
		if err != nil {
			http.Error(w, "driver claim invalid", http.StatusForbidden)
			return nil, false
		}
		return &id, true
	}
	http.Error(w, "forbidden", http.StatusForbidden)
	return nil, false
}
