package drivers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/keycloak"
)

type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

// Register wires the driver routes. The roster is back-office PII plus
// identity provisioning, so it is staff-only; a driver reaches only their own
// record through /drivers/me. RBAC is enforced here — the gateway only
// authenticates, it never checks roles.
func (h *Handler) Register(mux *http.ServeMux, mw func(http.Handler) http.Handler) {
	staff := func(fn http.HandlerFunc) http.Handler {
		var handler http.Handler = roleGuard([]string{"admin", "dispatcher"}, fn)
		if mw != nil {
			handler = mw(handler)
		}
		return handler
	}
	mux.Handle("POST /drivers", staff(h.handleCreate))
	mux.Handle("POST /drivers/onboard", staff(h.handleOnboard))
	mux.Handle("GET /drivers", staff(h.handleList))
	mux.Handle("GET /drivers/{id}", staff(h.handleGet))
	mux.Handle("PUT /drivers/{id}/duty", staff(h.handleStaffDuty))

	own := func(fn http.HandlerFunc) http.Handler {
		var handler http.Handler = roleGuard([]string{"driver"}, fn)
		if mw != nil {
			handler = mw(handler)
		}
		return handler
	}
	mux.Handle("GET /drivers/me", own(h.handleMe))
	mux.Handle("PUT /drivers/me/duty", own(h.handleMyDuty))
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

type dutyInput struct {
	OnDuty *bool `json:"on_duty"`
	// DriverID is read only with auth off, where no token names the driver.
	DriverID uuid.UUID `json:"driver_id"`
}

func decodeDuty(w http.ResponseWriter, r *http.Request) (dutyInput, bool) {
	var in dutyInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.OnDuty == nil {
		http.Error(w, "on_duty is required", http.StatusBadRequest)
		return in, false
	}
	return in, true
}

// self is the driver making the request: the token's subject, or with auth
// off the id the caller supplies.
func self(w http.ResponseWriter, r *http.Request, fallback uuid.UUID) (uuid.UUID, bool) {
	c, _ := auth.ClaimsFromContext(r.Context())
	if c == nil {
		if fallback == uuid.Nil {
			http.Error(w, "driver_id required", http.StatusBadRequest)
			return uuid.Nil, false
		}
		return fallback, true
	}
	id, err := uuid.Parse(c.Subject)
	if err != nil {
		http.Error(w, "driver claim invalid", http.StatusForbidden)
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) handleMe(w http.ResponseWriter, r *http.Request) {
	fallback, _ := uuid.Parse(r.URL.Query().Get("driver_id"))
	id, ok := self(w, r, fallback)
	if !ok {
		return
	}
	d, err := h.svc.Get(r.Context(), id)
	h.writeDriver(w, r, d, err)
}

func (h *Handler) handleMyDuty(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeDuty(w, r)
	if !ok {
		return
	}
	id, ok := self(w, r, in.DriverID)
	if !ok {
		return
	}
	d, err := h.svc.SetDuty(r.Context(), id, *in.OnDuty)
	h.writeDriver(w, r, d, err)
}

func (h *Handler) handleStaffDuty(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	in, ok := decodeDuty(w, r)
	if !ok {
		return
	}
	d, err := h.svc.SetDuty(r.Context(), id, *in.OnDuty)
	h.writeDriver(w, r, d, err)
}

func (h *Handler) writeDriver(w http.ResponseWriter, r *http.Request, d Driver, err error) {
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "driver duty", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(d)
}

// handleOnboard provisions a Keycloak login + the linked drivers row.
// Staff-only via the Register roleGuard: a driver/customer must never
// mint accounts.
func (h *Handler) handleOnboard(w http.ResponseWriter, r *http.Request) {
	var in OnboardInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if in.Name == "" || in.Email == "" {
		http.Error(w, "name and email are required", http.StatusBadRequest)
		return
	}

	d, invite, err := h.svc.Onboard(r.Context(), in)
	if errors.Is(err, keycloak.ErrUserExists) {
		http.Error(w, "a user with that email already exists", http.StatusConflict)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "onboard driver", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"driver": d, "invite": invite})
}

func (h *Handler) handleCreate(w http.ResponseWriter, r *http.Request) {
	var in CreateInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if in.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	d, err := h.svc.Create(r.Context(), in)
	if err != nil {
		h.log.ErrorContext(r.Context(), "create driver", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(d)
}

func (h *Handler) handleList(w http.ResponseWriter, r *http.Request) {
	// Opt-in pagination: with ?limit present, return one keyset page as
	// {drivers, next_cursor}; otherwise the full bare array (legacy shape
	// that dropdowns + name lookups depend on).
	if r.URL.Query().Get("limit") != "" {
		h.handleListPage(w, r)
		return
	}
	ds, err := h.svc.List(r.Context())
	if err != nil {
		h.log.ErrorContext(r.Context(), "list drivers", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if ds == nil {
		ds = []Driver{}
	}
	_ = json.NewEncoder(w).Encode(ds)
}

func (h *Handler) handleListPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f ListFilter
	if cur, err := cursor.Decode(q.Get("cursor")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	} else {
		f.Cursor = cur
	}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		f.Limit = n
	}
	page, err := h.svc.ListPage(r.Context(), f)
	if err != nil {
		h.log.ErrorContext(r.Context(), "list drivers page", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	resp := map[string]any{"drivers": page.Drivers}
	if next := cursor.Encode(page.Next); next != "" {
		resp["next_cursor"] = next
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *Handler) handleGet(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	d, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get driver", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(d)
}
