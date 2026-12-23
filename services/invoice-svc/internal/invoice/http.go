package invoice

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

type Handler struct {
	svc      *Service
	enricher *Enricher
	fetcher  PhotoFetcher
	log      *slog.Logger
	payments *payments.Engine
}

func NewHandler(svc *Service, enricher *Enricher, fetcher PhotoFetcher, log *slog.Logger) *Handler {
	return &Handler{svc: svc, enricher: enricher, fetcher: fetcher, log: log}
}

// UsePayments gives the handler the payment engine. Without it, or with no
// provider, invoices cannot be paid.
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
	mux.Handle("GET /invoices", wrap([]string{"admin", "dispatcher", "customer"}, h.list))
	mux.Handle("POST /invoices", wrap([]string{"admin", "dispatcher"}, h.create))
	mux.Handle("GET /invoices/export/csv", wrap([]string{"admin", "dispatcher"}, h.exportCSV))
	mux.Handle("GET /invoices/{id}", wrap([]string{"admin", "dispatcher", "customer"}, h.get))
	mux.Handle("PUT /invoices/{id}", wrap([]string{"admin", "dispatcher"}, h.setAmount))
	mux.Handle("GET /invoices/{id}/pdf", wrap([]string{"admin", "dispatcher", "customer"}, h.downloadPDF))
	mux.Handle("POST /invoices/{id}/pay", wrap([]string{"admin", "dispatcher", "customer"}, h.pay))
	mux.Handle("GET /invoices/{id}/payments", wrap([]string{"admin", "dispatcher"}, h.listPayments))
	mux.Handle("POST /invoices/{id}/reopen", wrap([]string{"admin", "dispatcher"}, h.reopen))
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
	inv, err := h.svc.Create(r.Context(), in)
	if err != nil {
		h.log.ErrorContext(r.Context(), "create invoice", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.decorate(r.Context(), &inv)
	writeJSON(w, http.StatusCreated, inv)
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
	if err := ValidateAmount(in.Amount); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	inv, err := h.svc.SetAmount(r.Context(), id, in.Amount)
	switch {
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrInvalidStatus), errors.Is(err, ErrOnHold):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		h.log.ErrorContext(r.Context(), "set invoice amount", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		h.decorate(r.Context(), &inv)
		writeJSON(w, http.StatusOK, inv)
	}
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	f := ListFilter{}
	if cid := r.URL.Query().Get("customer_id"); cid != "" {
		s := cid
		f.CustomerID = &s
	}
	if s := r.URL.Query().Get("status"); s != "" {
		f.Status = &s
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	if c != nil {
		isStaff := auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin")
		if !isStaff && auth.HasRole(c, "customer") {
			s := c.Subject
			f.CustomerID = &s
			f.HideDrafts = true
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
		h.log.ErrorContext(r.Context(), "list invoices", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	items := make([]*Invoice, len(page.Invoices))
	for i := range page.Invoices {
		items[i] = &page.Invoices[i]
	}
	h.decorate(r.Context(), items...)
	if !staffView(c) {
		for i := range page.Invoices {
			page.Invoices[i].hideFromCustomer()
		}
	}
	resp := map[string]any{"items": page.Invoices}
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
	inv, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get invoice", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !canAccessInvoice(r, inv) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if c, _ := auth.ClaimsFromContext(r.Context()); !staffView(c) {
		inv.hideFromCustomer()
	}
	h.decorate(r.Context(), &inv)
	writeJSON(w, http.StatusOK, inv)
}

func (h *Handler) downloadPDF(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	inv, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get invoice", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !canAccessInvoice(r, inv) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	// Pull in job + ticket + customer + driver so the PDF carries the full
	// trip story. Enrichment errors fall back to a stub view rather than
	// failing the download — old draft invoices with no linked job still work.
	enriched := EnrichedInvoice{Invoice: inv}
	if h.enricher != nil {
		ev, eerr := h.enricher.Enrich(r.Context(), inv)
		if eerr != nil {
			h.log.WarnContext(r.Context(), "enrich invoice for pdf", "err", eerr, "id", inv.ID)
		} else {
			enriched = ev
		}
	}
	pdfBytes, err := GeneratePDF(r.Context(), enriched, &PDFOptions{Fetcher: h.fetcher})
	if err != nil {
		h.log.ErrorContext(r.Context(), "generate pdf", "err", err)
		http.Error(w, "failed to generate pdf", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="invoice_%s.pdf"`, inv.ID.String()[:8]))
	w.WriteHeader(http.StatusOK)
	w.Write(pdfBytes)
}

func (h *Handler) exportCSV(w http.ResponseWriter, r *http.Request) {
	var f ListFilter
	if customerID := r.URL.Query().Get("customer_id"); customerID != "" {
		f.CustomerID = &customerID
	}
	if status := r.URL.Query().Get("status"); status != "" {
		f.Status = &status
	}
	// CSV wants every row — page through until the stream ends. The
	// cursor is opaque so we don't need to ORDER ourselves; List
	// already does (created_at DESC, id DESC).
	all := []Invoice{}
	for {
		page, err := h.svc.List(r.Context(), f)
		if err != nil {
			h.log.ErrorContext(r.Context(), "list invoices", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		all = append(all, page.Invoices...)
		if page.Next.Empty() {
			break
		}
		f.Cursor = page.Next
	}

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="invoices_export.csv"`)
	w.WriteHeader(http.StatusOK)

	csvWriter := csv.NewWriter(w)
	_ = csvWriter.Write([]string{"ID", "Customer ID", "Job ID", "Amount", "Status", "Created At"})

	for _, inv := range all {
		custID := ""
		if inv.CustomerID != nil {
			custID = *inv.CustomerID
		}
		jobID := ""
		if inv.JobID != nil {
			jobID = *inv.JobID
		}
		_ = csvWriter.Write([]string{
			inv.ID.String(),
			custID,
			jobID,
			fmt.Sprintf("%.2f", inv.Amount),
			inv.Status,
			inv.CreatedAt.Format("2006-01-02T15:04:05Z"),
		})
	}
	csvWriter.Flush()
}

// staffView: auth off counts as staff.
func staffView(c *auth.Claims) bool {
	return c == nil || auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin")
}

func (inv *Invoice) hideFromCustomer() {
	inv.DetentionMinutes, inv.DetentionSuggestedCents = nil, nil
	inv.Disputed = false
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func canAccessInvoice(r *http.Request, inv Invoice) bool {
	c, _ := auth.ClaimsFromContext(r.Context())
	if c == nil {
		return true
	}
	if auth.HasRole(c, "admin") || auth.HasRole(c, "dispatcher") {
		return true
	}
	if auth.HasRole(c, "customer") {
		// A draft has no amount yet, so it reads as not found.
		return inv.Status != StatusDraft && inv.CustomerID != nil && *inv.CustomerID == c.Subject
	}
	return false
}

// decorate fills payable and payment. Callers have already checked that the
// reader may see these invoices. A failed read leaves both off.
func (h *Handler) decorate(ctx context.Context, invs ...*Invoice) {
	if !h.payments.Enabled() || len(invs) == 0 {
		return
	}
	ids := make([]uuid.UUID, len(invs))
	for i, inv := range invs {
		ids[i] = inv.ID
	}
	latest, err := h.payments.Latest(ctx, ids)
	if err != nil {
		h.log.ErrorContext(ctx, "read invoice payments", "err", err)
		return
	}
	for _, inv := range invs {
		inv.Payable = !inv.OnHold && payableStatus(inv.Status, inv.Amount, inv.CustomerID)
		if p, ok := latest[inv.ID]; ok {
			inv.Payment = &p
		}
	}
}

// visible loads the invoice named in the path, answering 404 when the caller
// may not see it.
func (h *Handler) visible(w http.ResponseWriter, r *http.Request) (Invoice, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return Invoice{}, false
	}
	inv, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) || (err == nil && !canAccessInvoice(r, inv)) {
		http.Error(w, "not found", http.StatusNotFound)
		return Invoice{}, false
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get invoice", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return Invoice{}, false
	}
	return inv, true
}

// respond writes the invoice as it is now.
func (h *Handler) respond(w http.ResponseWriter, r *http.Request, id uuid.UUID, code int) {
	inv, err := h.svc.Get(r.Context(), id)
	if err != nil {
		h.log.ErrorContext(r.Context(), "get invoice", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.decorate(r.Context(), &inv)
	if c, _ := auth.ClaimsFromContext(r.Context()); !staffView(c) {
		inv.hideFromCustomer()
	}
	writeJSON(w, code, inv)
}

// pay starts a payment of the invoice's own amount. The optional body names
// the amount the payer confirmed, which can only refuse the request.
func (h *Handler) pay(w http.ResponseWriter, r *http.Request) {
	key, ok := payments.ClientKey(r)
	if !ok {
		http.Error(w, "invalid Idempotency-Key", http.StatusBadRequest)
		return
	}
	inv, ok := h.visible(w, r)
	if !ok {
		return
	}
	if !h.payments.Enabled() {
		payments.WriteUnavailable(w)
		return
	}
	expected, err := payments.ExpectedAmount(r)
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	paymentID, created, err := h.payments.Start(r.Context(), inv.ID, key, expected)
	switch {
	case errors.Is(err, payments.ErrAmountChanged):
		payments.WriteAmountChanged(w)
		return
	case errors.Is(err, payments.ErrAlreadyPaid), errors.Is(err, payments.ErrNotPayable), errors.Is(err, ErrOnHold):
		http.Error(w, "invoice: "+err.Error(), http.StatusConflict)
		return
	case err != nil:
		h.log.ErrorContext(r.Context(), "start invoice payment", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !created {
		h.respond(w, r, inv.ID, http.StatusOK)
		return
	}
	if err := h.payments.Send(r.Context(), paymentID); err != nil {
		// The intent stands; the poller retries with the same key.
		h.log.WarnContext(r.Context(), "send invoice payment", "payment_id", paymentID, "err", err)
	}
	h.respond(w, r, inv.ID, http.StatusAccepted)
}

func (h *Handler) listPayments(w http.ResponseWriter, r *http.Request) {
	inv, ok := h.visible(w, r)
	if !ok {
		return
	}
	items := []payments.Attempt{}
	if h.payments.Enabled() {
		var err error
		if items, err = h.payments.Attempts(r.Context(), inv.ID); err != nil {
			h.log.ErrorContext(r.Context(), "list invoice payments", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"payments": items})
}

func (h *Handler) reopen(w http.ResponseWriter, r *http.Request) {
	inv, ok := h.visible(w, r)
	if !ok {
		return
	}
	if h.payments == nil {
		payments.WriteUnavailable(w)
		return
	}
	switch err := h.payments.Reopen(r.Context(), inv.ID); {
	case errors.Is(err, payments.ErrNotReturned):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		h.log.ErrorContext(r.Context(), "reopen invoice", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		h.respond(w, r, inv.ID, http.StatusOK)
	}
}
