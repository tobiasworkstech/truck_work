package truck

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/tobiasworkstech/truck_work/pkg/auth"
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
	mux.Handle("GET /trucks", wrap([]string{"admin", "dispatcher"}, h.list))
	mux.Handle("POST /trucks", wrap([]string{"admin"}, h.create))
	mux.Handle("GET /trucks/{id}", wrap([]string{"admin", "dispatcher"}, h.get))
	mux.Handle("POST /trucks/{id}/status", wrap([]string{"admin", "dispatcher"}, h.updateStatus))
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
	if in.Name == "" || in.Type == "" || in.Status == "" {
		http.Error(w, "name, type, and status are required", http.StatusBadRequest)
		return
	}
	if !validStatus(in.Status) {
		http.Error(w, "status must be one of: available, in_use, maintenance, retired", http.StatusBadRequest)
		return
	}
	it, err := h.svc.Create(r.Context(), in)
	if err != nil {
		h.log.ErrorContext(r.Context(), "create item", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, it)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.List(r.Context())
	if err != nil {
		h.log.ErrorContext(r.Context(), "list items", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	it, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get item", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

func (h *Handler) updateStatus(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Status == "" {
		http.Error(w, "status required", http.StatusBadRequest)
		return
	}
	if !validStatus(body.Status) {
		http.Error(w, "status must be one of: available, in_use, maintenance, retired", http.StatusBadRequest)
		return
	}
	it, err := h.svc.UpdateStatus(r.Context(), id, body.Status)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if errors.Is(err, ErrInvalidTransition) {
		http.Error(w, "invalid truck status transition", http.StatusConflict)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "update item status", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
