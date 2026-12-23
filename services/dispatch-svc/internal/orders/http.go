package orders

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/jobs"
)

type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

func (h *Handler) Register(mux *http.ServeMux, ordersMW, schedulesMW func(http.Handler) http.Handler) {
	wrap := func(mw func(http.Handler) http.Handler, roles []string, fn http.HandlerFunc) http.Handler {
		var handler http.Handler = roleGuard(roles, fn)
		if mw != nil {
			handler = mw(handler)
		}
		return handler
	}
	readers := []string{"dispatcher", "admin", "customer"}
	staff := []string{"dispatcher", "admin"}
	mux.Handle("POST /orders", wrap(ordersMW, staff, h.create))
	mux.Handle("GET /orders", wrap(ordersMW, readers, h.list))
	mux.Handle("GET /orders/{id}", wrap(ordersMW, readers, h.get))
	mux.Handle("POST /orders/{id}/cancel", wrap(ordersMW, staff, h.cancel))
	mux.Handle("POST /order-schedules", wrap(schedulesMW, staff, h.createSchedule))
	mux.Handle("GET /order-schedules", wrap(schedulesMW, staff, h.listSchedules))
	mux.Handle("POST /order-schedules/{id}/pause", wrap(schedulesMW, staff, h.setActive(false)))
	mux.Handle("POST /order-schedules/{id}/resume", wrap(schedulesMW, staff, h.setActive(true)))
}

func roleGuard(roles []string, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, _ := auth.ClaimsFromContext(r.Context())
		if c == nil || slices.ContainsFunc(roles, func(role string) bool { return auth.HasRole(c, role) }) {
			fn(w, r)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
	}
}

// owner is set when the caller may only see their own orders.
func owner(w http.ResponseWriter, r *http.Request) (*uuid.UUID, bool) {
	c, _ := auth.ClaimsFromContext(r.Context())
	if c == nil || auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin") {
		return nil, true
	}
	id, err := uuid.Parse(c.Subject)
	if err != nil {
		http.Error(w, "customer claim invalid", http.StatusForbidden)
		return nil, false
	}
	return &id, true
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in CreateInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if msg := in.invalid(); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	o, err := h.svc.Create(r.Context(), in)
	if h.failed(w, r, "create order", err) {
		return
	}
	writeJSON(w, http.StatusCreated, o)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	own, ok := owner(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := ListFilter{Status: q.Get("status")}
	switch f.Status {
	case "", StatusOpen, StatusCompleted, StatusCancelled:
	default:
		http.Error(w, "invalid status", http.StatusBadRequest)
		return
	}
	if cid := q.Get("customer_id"); cid != "" {
		id, err := uuid.Parse(cid)
		if err != nil {
			http.Error(w, "invalid customer_id", http.StatusBadRequest)
			return
		}
		f.CustomerID = &id
	}
	if own != nil {
		f.CustomerID = own
	}
	cur, err := cursor.Decode(q.Get("cursor"))
	if err != nil {
		http.Error(w, "invalid cursor", http.StatusBadRequest)
		return
	}
	f.Cursor = cur
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		f.Limit = n
	}
	page, err := h.svc.List(r.Context(), f)
	if h.failed(w, r, "list orders", err) {
		return
	}
	if own != nil {
		for i := range page.Orders {
			page.Orders[i].Notes = ""
		}
	}
	resp := map[string]any{"orders": page.Orders}
	if next := cursor.Encode(page.Next); next != "" {
		resp["next_cursor"] = next
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	own, ok := owner(w, r)
	if !ok {
		return
	}
	o, err := h.svc.Get(r.Context(), id)
	if err == nil && own != nil && o.CustomerID != *own {
		err = ErrNotFound
	}
	if h.failed(w, r, "get order", err) {
		return
	}
	if own != nil {
		o.Notes = ""
	}
	writeJSON(w, http.StatusOK, o)
}

// cancelWhy takes a job cancel code as the reason; anything else is kept as the
// note under "other".
func cancelWhy(reason string) jobs.Why {
	reason = strings.TrimSpace(reason)
	switch reason {
	case "":
		return jobs.Why{}
	case "customer_request", "weather", "site_closed", "no_driver", "duplicate", "other":
		return jobs.Why{Reason: reason}
	}
	return jobs.Why{Reason: "other", Note: reason}
}

func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if utf8.RuneCountInString(body.Reason) > 500 {
		http.Error(w, "reason must be at most 500 characters", http.StatusBadRequest)
		return
	}
	o, err := h.svc.Cancel(r.Context(), id, cancelWhy(body.Reason))
	if h.failed(w, r, "cancel order", err) {
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (h *Handler) createSchedule(w http.ResponseWriter, r *http.Request) {
	var in Schedule
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if msg := in.invalid(); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	sc, err := h.svc.CreateSchedule(r.Context(), in)
	if h.failed(w, r, "create order schedule", err) {
		return
	}
	writeJSON(w, http.StatusCreated, sc)
}

func (h *Handler) listSchedules(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListSchedules(r.Context())
	if h.failed(w, r, "list order schedules", err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"order_schedules": out})
}

func (h *Handler) setActive(active bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		sc, err := h.svc.SetActive(r.Context(), id, active)
		if h.failed(w, r, "set order schedule active", err) {
			return
		}
		writeJSON(w, http.StatusOK, sc)
	}
}

// failed writes the response for err and reports whether there was one.
func (h *Handler) failed(w http.ResponseWriter, r *http.Request, what string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrScheduleNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrNotOpen):
		http.Error(w, "order is already completed", http.StatusConflict)
	case errors.Is(err, ErrUnknownCustomer):
		http.Error(w, "unknown customer", http.StatusBadRequest)
	default:
		h.log.ErrorContext(r.Context(), what, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return uuid.Nil, false
	}
	return id, true
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
