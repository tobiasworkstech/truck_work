package payout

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
	mux.Handle("GET /payouts", wrap([]string{"admin", "dispatcher", "driver"}, h.list))
	mux.Handle("POST /payouts", wrap([]string{"admin", "dispatcher"}, h.create))
	mux.Handle("GET /payouts/{id}", wrap([]string{"admin", "dispatcher", "driver"}, h.get))
	mux.Handle("PUT /payouts/{id}", wrap([]string{"admin", "dispatcher"}, h.setAmount))
	mux.Handle("POST /payouts/{id}/pay", wrap([]string{"admin", "dispatcher"}, h.markPaid))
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
	if in.Amount < 0 {
		http.Error(w, "amount cannot be negative", http.StatusBadRequest)
		return
	}
	if in.DriverID == "" {
		http.Error(w, "driver_id is required", http.StatusBadRequest)
		return
	}
	p, err := h.svc.Create(r.Context(), in)
	switch {
	case errors.Is(err, ErrAlreadyExists):
		http.Error(w, "a payout already exists for this job", http.StatusConflict)
		return
	case errors.Is(err, ErrJobUnknown):
		http.Error(w, "unknown job_id", http.StatusBadRequest)
		return
	case errors.Is(err, ErrDriverMismatch):
		http.Error(w, "driver is not assigned to this job", http.StatusBadRequest)
		return
	case err != nil:
		h.log.ErrorContext(r.Context(), "create payout", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	f := ListFilter{}
	if s := r.URL.Query().Get("status"); s != "" {
		f.Status = &s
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
	}
	if f.DriverID == nil {
		if d := r.URL.Query().Get("driver_id"); d != "" {
			uid, err := uuid.Parse(d)
			if err != nil {
				http.Error(w, "invalid driver_id", http.StatusBadRequest)
				return
			}
			f.DriverID = &uid
		}
	}
	q := r.URL.Query()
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
		h.log.ErrorContext(r.Context(), "list payouts", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	resp := map[string]any{"items": page.Payouts}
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
	p, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get payout", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	if c != nil {
		isStaff := auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin")
		if !isStaff && auth.HasRole(c, "driver") && p.DriverID.String() != c.Subject {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *Handler) setAmount(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var in struct {
		Amount float64 `json:"amount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	p, err := h.svc.SetAmount(r.Context(), id, in.Amount)
	switch {
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case errors.Is(err, ErrInvalidStatus):
		http.Error(w, "payout cannot be edited in its current status", http.StatusConflict)
		return
	case err != nil:
		h.log.ErrorContext(r.Context(), "set payout amount", "err", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *Handler) markPaid(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	p, err := h.svc.MarkPaid(r.Context(), id)
	switch {
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case errors.Is(err, ErrInvalidStatus):
		http.Error(w, "payout must be in pending status to mark paid", http.StatusConflict)
		return
	case err != nil:
		// MarkPaid may return the row plus a publish error — log and still return 200.
		h.log.ErrorContext(r.Context(), "mark payout paid", "err", err, "payout_id", id)
		if p.ID == uuid.Nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusOK, p)
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
