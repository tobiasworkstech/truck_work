package payout

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

type Handler struct {
	svc *Service
	log *slog.Logger

	payments *payments.Engine
	store    ObjectStore
	zone     *time.Location
}

func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

// UsePayments gives the handler the payment engine. Without it, or with no
// provider, POST /payouts/{id}/pay marks the payout paid.
func (h *Handler) UsePayments(e *payments.Engine) *Handler {
	h.payments = e
	return h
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
	mux.Handle("GET /payouts/{id}/payments", wrap([]string{"admin", "dispatcher"}, h.listPayments))
	mux.Handle("POST /payouts/{id}/reopen", wrap([]string{"admin", "dispatcher"}, h.reopen))
	h.registerExpenses(mux, wrap)
	// The bank calls this directly; its signature is the authentication.
	if h.payments.Enabled() {
		mux.Handle(payments.WebhookPath, h.payments.Webhook())
	}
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
	h.decorate(r.Context(), &p)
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
			f.HideReassigned = true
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
	items := make([]*Payout, len(page.Payouts))
	for i := range page.Payouts {
		items[i] = &page.Payouts[i]
	}
	h.decorate(r.Context(), items...)
	if !staffView(c) {
		for i := range page.Payouts {
			page.Payouts[i].hideFromDriver()
		}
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
		if !isStaff {
			hidden, err := h.svc.HiddenFromDriver(r.Context(), p)
			if err != nil {
				h.log.ErrorContext(r.Context(), "get payout", "err", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			if hidden {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
		}
	}
	h.decorate(r.Context(), &p)
	if !staffView(c) {
		p.hideFromDriver()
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
	h.decorate(r.Context(), &p)
	writeJSON(w, http.StatusOK, p)
}

func (h *Handler) markPaid(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if h.payments.Enabled() {
		h.pay(w, r, id)
		return
	}
	expected, err := payments.ExpectedAmount(r)
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	p, err := h.svc.MarkPaidExpecting(r.Context(), id, expected)
	switch {
	case errors.Is(err, payments.ErrAmountChanged):
		payments.WriteAmountChanged(w)
		return
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case errors.Is(err, ErrInvalidStatus):
		http.Error(w, "payout must be in pending status to mark paid", http.StatusConflict)
		return
	case errors.Is(err, ErrNothingToPay):
		http.Error(w, "payout has nothing to pay", http.StatusConflict)
		return
	case errors.Is(err, ErrReassigned):
		http.Error(w, "the job was reassigned; wait until it is completed", http.StatusConflict)
		return
	case err != nil:
		// MarkPaid may return the row plus a publish error — log and still return 200.
		h.log.ErrorContext(r.Context(), "mark payout paid", "err", err, "payout_id", id)
		if p.ID == uuid.Nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	h.decorate(r.Context(), &p)
	writeJSON(w, http.StatusOK, p)
}

// staffView: auth off counts as staff.
func staffView(c *auth.Claims) bool {
	return c == nil || auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin")
}

// hideFromDriver leaves a driver only "processing" or "paid" about a payment:
// no failure code, and a failed or returned one reads as not yet paid.
func (p *Payout) hideFromDriver() {
	p.DetentionMinutes, p.DetentionSuggestedCents = nil, nil
	p.AwaitingCompletion = false
	p.Payable = false
	if p.Status == payments.StatusPaymentReturned {
		p.Status = StatusPending
	}
	if p.Payment != nil && p.Payment.State != payments.StateProcessing && p.Payment.State != payments.StateSettled {
		p.Payment = nil
	}
	if p.Payment != nil {
		p.Payment.FailureCode = ""
	}
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// decorate fills payable and payment. A failed read leaves both off.
func (h *Handler) decorate(ctx context.Context, payouts ...*Payout) {
	if !h.payments.Enabled() || len(payouts) == 0 {
		return
	}
	ids := make([]uuid.UUID, len(payouts))
	for i, p := range payouts {
		ids[i] = p.ID
	}
	latest, err := h.payments.Latest(ctx, ids)
	if err != nil {
		h.log.ErrorContext(ctx, "read payout payments", "err", err)
		return
	}
	waiting, err := h.svc.repo.awaiting(ctx, payouts)
	if err != nil {
		h.log.ErrorContext(ctx, "read payout payments", "err", err)
		return
	}
	for _, p := range payouts {
		unpaid := p.Status == StatusPending || p.Status == payments.StatusPaymentReturned
		p.AwaitingCompletion = waiting[p.ID] && (unpaid || p.Status == StatusDraft)
		p.Payable = unpaid && p.TotalCents > 0 && !waiting[p.ID]
		if info, ok := latest[p.ID]; ok {
			p.Payment = &info
		}
	}
}

// respond writes the payout as it is now.
func (h *Handler) respond(w http.ResponseWriter, r *http.Request, id uuid.UUID, code int) {
	p, err := h.svc.Get(r.Context(), id)
	switch {
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case err != nil:
		h.log.ErrorContext(r.Context(), "get payout", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.decorate(r.Context(), &p)
	writeJSON(w, code, p)
}

// pay starts a transfer of the payout's amount to its driver.
func (h *Handler) pay(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	key, ok := payments.ClientKey(r)
	if !ok {
		http.Error(w, "invalid Idempotency-Key", http.StatusBadRequest)
		return
	}
	expected, err := payments.ExpectedAmount(r)
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	paymentID, created, err := h.payments.Start(r.Context(), id, key, expected)
	switch {
	case errors.Is(err, payments.ErrAmountChanged):
		payments.WriteAmountChanged(w)
		return
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case errors.Is(err, payments.ErrAlreadyPaid):
		// Paying a paid payout changes nothing, as without a provider.
		h.respond(w, r, id, http.StatusOK)
		return
	case errors.Is(err, payments.ErrNotPayable):
		http.Error(w, "payout: "+err.Error(), http.StatusConflict)
		return
	case errors.Is(err, ErrReassigned):
		http.Error(w, "the job was reassigned; wait until it is completed", http.StatusConflict)
		return
	case errors.Is(err, ErrJobNotCompleted):
		http.Error(w, "the job is not completed yet; pay the driver after completion", http.StatusConflict)
		return
	case err != nil:
		h.log.ErrorContext(r.Context(), "start payout payment", "err", err, "payout_id", id)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !created {
		h.respond(w, r, id, http.StatusOK)
		return
	}
	if err := h.payments.Send(r.Context(), paymentID); err != nil {
		// The intent stands; the poller retries with the same key.
		h.log.WarnContext(r.Context(), "send payout payment", "payment_id", paymentID, "err", err)
	}
	h.respond(w, r, id, http.StatusAccepted)
}

func (h *Handler) listPayments(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if _, err := h.svc.Get(r.Context(), id); errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	} else if err != nil {
		h.log.ErrorContext(r.Context(), "get payout", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	items := []payments.Attempt{}
	if h.payments.Enabled() {
		if items, err = h.payments.Attempts(r.Context(), id); err != nil {
			h.log.ErrorContext(r.Context(), "list payout payments", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": items})
}

func (h *Handler) reopen(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if h.payments == nil {
		payments.WriteUnavailable(w)
		return
	}
	switch err := h.payments.Reopen(r.Context(), id); {
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, payments.ErrNotReturned):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		h.log.ErrorContext(r.Context(), "reopen payout", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		h.respond(w, r, id, http.StatusOK)
	}
}
