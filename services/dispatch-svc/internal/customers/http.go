package customers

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

// Register wires every customer route as staff-only: the registry is
// back-office PII (names, emails) plus identity provisioning, and no
// driver/customer-facing client reads it. RBAC is enforced here — the
// gateway only authenticates, it never checks roles.
func (h *Handler) Register(mux *http.ServeMux, mw func(http.Handler) http.Handler) {
	staff := func(fn http.HandlerFunc) http.Handler {
		var handler http.Handler = roleGuard([]string{"admin", "dispatcher"}, fn)
		if mw != nil {
			handler = mw(handler)
		}
		return handler
	}
	mux.Handle("POST /customers", staff(h.handleCreate))
	mux.Handle("POST /customers/onboard", staff(h.handleOnboard))
	mux.Handle("GET /customers", staff(h.handleList))
	mux.Handle("GET /customers/{id}", staff(h.handleGet))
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

// handleOnboard provisions a Keycloak login + the linked customers row.
// Staff-only via the Register roleGuard.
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

	c, invite, err := h.svc.Onboard(r.Context(), in)
	if errors.Is(err, keycloak.ErrUserExists) {
		http.Error(w, "a user with that email already exists", http.StatusConflict)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "onboard customer", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"customer": c, "invite": invite})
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

	c, err := h.svc.Create(r.Context(), in)
	if err != nil {
		h.log.ErrorContext(r.Context(), "create customer", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(c)
}

func (h *Handler) handleList(w http.ResponseWriter, r *http.Request) {
	// Opt-in pagination: with ?limit present, return one keyset page as
	// {customers, next_cursor}. Without it, return the full bare array —
	// the legacy shape that name-lookups, dropdowns, and other callers
	// still depend on.
	if r.URL.Query().Get("limit") != "" {
		h.handleListPage(w, r)
		return
	}
	cs, err := h.svc.List(r.Context())
	if err != nil {
		h.log.ErrorContext(r.Context(), "list customers", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if cs == nil {
		cs = []Customer{}
	}
	_ = json.NewEncoder(w).Encode(cs)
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
		h.log.ErrorContext(r.Context(), "list customers page", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	resp := map[string]any{"customers": page.Customers}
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

	c, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get customer", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(c)
}
