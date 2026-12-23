package bookings

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
)

const (
	maxPlace    = 500
	maxMaterial = 100
	maxNotes    = 1000
	maxReason   = 500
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
	everyone := []string{"dispatcher", "admin", "customer"}
	staff := []string{"dispatcher", "admin"}
	mux.Handle("POST /booking-requests", wrap(everyone, h.create))
	mux.Handle("GET /booking-requests", wrap(everyone, h.list))
	mux.Handle("GET /booking-requests/{id}", wrap(everyone, h.get))
	mux.Handle("POST /booking-requests/{id}/approve", wrap(staff, h.approve))
	mux.Handle("POST /booking-requests/{id}/decline", wrap(staff, h.decline))
	mux.Handle("POST /booking-requests/{id}/withdraw", wrap([]string{"customer"}, h.withdraw))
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

// caller says who is asking. owner is set when they may only see their own
// requests; it is nil for staff and with auth off.
func caller(w http.ResponseWriter, r *http.Request) (owner *uuid.UUID, sub string, ok bool) {
	c, _ := auth.ClaimsFromContext(r.Context())
	if c == nil {
		return nil, "", true
	}
	if auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin") {
		return nil, c.Subject, true
	}
	id, err := uuid.Parse(c.Subject)
	if err != nil {
		http.Error(w, "customer claim invalid", http.StatusForbidden)
		return nil, "", false
	}
	return &id, c.Subject, true
}

// view hides what only staff may see.
func view(b Booking, owner *uuid.UUID) Booking {
	if owner != nil {
		b.DecidedBy = ""
	}
	return b
}

func (in *CreateInput) invalid() string {
	in.Pickup, in.Dropoff = strings.TrimSpace(in.Pickup), strings.TrimSpace(in.Dropoff)
	long := func(s string, n int) bool { return utf8.RuneCountInString(s) > n }
	switch {
	case in.CustomerID == uuid.Nil || in.Pickup == "" || in.Dropoff == "" || in.RequestedFor.IsZero():
		return "customer_id, pickup, dropoff, requested_for required"
	case long(in.Pickup, maxPlace) || long(in.Dropoff, maxPlace):
		return "pickup and dropoff must be at most 500 characters"
	case long(in.Material, maxMaterial):
		return "material must be at most 100 characters"
	case long(in.Notes, maxNotes):
		return "notes must be at most 1000 characters"
	case !validCoord(in.PickupLat, in.PickupLng) || !validCoord(in.DropoffLat, in.DropoffLng):
		return "coordinates out of range"
	}
	return ""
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

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	owner, _, ok := caller(w, r)
	if !ok {
		return
	}
	var in CreateInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	// A customer asks for themselves, whatever the body says.
	if owner != nil {
		in.CustomerID = *owner
	}
	if msg := in.invalid(); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	b, err := h.svc.Create(r.Context(), in)
	if h.failed(w, r, "create booking request", err) {
		return
	}
	writeJSON(w, http.StatusCreated, view(b, owner))
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	owner, _, ok := caller(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	f := ListFilter{Status: Status(q.Get("status"))}
	if f.Status != "" && !f.Status.Valid() {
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
	if owner != nil {
		f.CustomerID = owner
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
	if h.failed(w, r, "list booking requests", err) {
		return
	}
	for i := range page.Bookings {
		page.Bookings[i] = view(page.Bookings[i], owner)
	}
	resp := map[string]any{"booking_requests": page.Bookings}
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
	owner, _, ok := caller(w, r)
	if !ok {
		return
	}
	b, err := h.svc.Get(r.Context(), id)
	if err == nil && owner != nil && b.CustomerID != *owner {
		err = ErrNotFound
	}
	if h.failed(w, r, "get booking request", err) {
		return
	}
	writeJSON(w, http.StatusOK, view(b, owner))
}

func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body ApproveInput
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if body.ScheduledAt != nil && body.ScheduledAt.IsZero() {
		http.Error(w, "invalid scheduled_at", http.StatusBadRequest)
		return
	}
	if !validCoord(body.PickupLat, body.PickupLng) || !validCoord(body.DropoffLat, body.DropoffLng) {
		http.Error(w, "coordinates must come in pairs and be in range", http.StatusBadRequest)
		return
	}
	_, sub, ok := caller(w, r)
	if !ok {
		return
	}
	b, j, err := h.svc.Approve(r.Context(), id, body, sub)
	if h.failed(w, r, "approve booking request", err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"booking_request": b, "job": j})
}

func (h *Handler) decline(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	body.Reason = strings.TrimSpace(body.Reason)
	if body.Reason == "" || utf8.RuneCountInString(body.Reason) > maxReason {
		http.Error(w, "reason required, at most 500 characters", http.StatusBadRequest)
		return
	}
	_, sub, ok := caller(w, r)
	if !ok {
		return
	}
	b, err := h.svc.Decline(r.Context(), id, body.Reason, sub)
	if h.failed(w, r, "decline booking request", err) {
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (h *Handler) withdraw(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	// The route admits only customers, so someone who is also staff still
	// withdraws nothing but their own.
	var owner *uuid.UUID
	sub := ""
	if c, _ := auth.ClaimsFromContext(r.Context()); c != nil {
		uid, err := uuid.Parse(c.Subject)
		if err != nil {
			http.Error(w, "customer claim invalid", http.StatusForbidden)
			return
		}
		owner, sub = &uid, c.Subject
	}
	b, err := h.svc.Withdraw(r.Context(), id, owner, sub)
	if h.failed(w, r, "withdraw booking request", err) {
		return
	}
	writeJSON(w, http.StatusOK, view(b, owner))
}

// failed writes the response for err and reports whether there was one.
func (h *Handler) failed(w http.ResponseWriter, r *http.Request, what string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrDecided):
		http.Error(w, "booking request is already decided", http.StatusConflict)
	case errors.Is(err, ErrTooMany):
		http.Error(w, "too many pending booking requests", http.StatusTooManyRequests)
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
