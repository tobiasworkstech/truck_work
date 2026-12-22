package invoice

import (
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
)

type Handler struct {
	svc      *Service
	enricher *Enricher
	fetcher  PhotoFetcher
	log      *slog.Logger
}

func NewHandler(svc *Service, enricher *Enricher, fetcher PhotoFetcher, log *slog.Logger) *Handler {
	return &Handler{svc: svc, enricher: enricher, fetcher: fetcher, log: log}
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
	case errors.Is(err, ErrInvalidStatus):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		h.log.ErrorContext(r.Context(), "set invoice amount", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusOK, inv)
	}
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	f := ListFilter{}
	if cid := r.URL.Query().Get("customer_id"); cid != "" {
		s := cid
		f.CustomerID = &s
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
