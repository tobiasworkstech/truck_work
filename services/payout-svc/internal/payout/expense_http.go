package payout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/imgsniff"
)

// ObjectStore keeps receipt photos.
type ObjectStore interface {
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Get(ctx context.Context, key string) (io.ReadCloser, string, int64, error)
	Delete(ctx context.Context, key string) error
}

// UseStore enables receipt photos.
func (h *Handler) UseStore(s ObjectStore) *Handler {
	h.store = s
	return h
}

// UseSettlementZone sets the time zone statement dates are read in.
func (h *Handler) UseSettlementZone(z *time.Location) *Handler {
	h.zone = z
	return h
}

func (h *Handler) registerExpenses(mux *http.ServeMux, wrap func([]string, http.HandlerFunc) http.Handler) {
	staff := []string{"admin", "dispatcher"}
	both := []string{"admin", "dispatcher", "driver"}
	mux.Handle("POST /expenses", wrap([]string{"driver"}, h.submitExpense))
	mux.Handle("GET /expenses", wrap(both, h.listExpenses))
	mux.Handle("GET /expenses/{id}/receipt", wrap(both, h.receipt))
	mux.Handle("POST /expenses/{id}/approve", wrap(staff, h.approveExpense))
	mux.Handle("POST /expenses/{id}/reject", wrap(staff, h.rejectExpense))
	mux.Handle("GET /settlements", wrap(both, h.settlement))
	mux.Handle("GET /settlements/pdf", wrap(both, h.settlementPDF))
	mux.Handle("POST /settlement-adjustments", wrap(staff, h.addAdjustment))
}

// ownDriver is the caller's driver id when they are not staff.
func ownDriver(w http.ResponseWriter, c *auth.Claims) (*uuid.UUID, bool) {
	if staffView(c) {
		return nil, true
	}
	id, err := uuid.Parse(c.Subject)
	if err != nil {
		http.Error(w, "driver claim invalid", http.StatusForbidden)
		return nil, false
	}
	return &id, true
}

func (h *Handler) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	h.log.ErrorContext(r.Context(), what, "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func (h *Handler) submitExpense(w http.ResponseWriter, r *http.Request) {
	var key uuid.UUID
	if v := r.Header.Get("Idempotency-Key"); v != "" {
		var err error
		if key, err = uuid.Parse(v); err != nil || key == uuid.Nil {
			http.Error(w, "Idempotency-Key must be a UUID", http.StatusBadRequest)
			return
		}
	}
	if err := r.ParseMultipartForm(20 << 20); err != nil {
		http.Error(w, "send multipart/form-data", http.StatusBadRequest)
		return
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	// Auth off: the driver is named in the form.
	driver := r.FormValue("driver_id")
	if c != nil {
		driver = c.Subject
	}
	driverID, err := uuid.Parse(driver)
	if err != nil {
		http.Error(w, "driver_id required", http.StatusBadRequest)
		return
	}
	jobID, err := uuid.Parse(r.FormValue("job_id"))
	if err != nil {
		http.Error(w, "job_id required", http.StatusBadRequest)
		return
	}
	cents, err := strconv.ParseInt(r.FormValue("amount_cents"), 10, 64)
	if err != nil {
		http.Error(w, "amount_cents must be a whole number", http.StatusBadRequest)
		return
	}
	in := NewExpense{ID: uuid.New(), DriverID: driverID, JobID: jobID, Key: key,
		Kind: r.FormValue("kind"), AmountCents: cents, Note: strings.TrimSpace(r.FormValue("note"))}
	if msg := invalidExpense(in.Kind, in.AmountCents, in.Note); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	// A repeat is answered even if the driver has since lost the job.
	if key != uuid.Nil {
		old, err := h.svc.ExpenseByKey(r.Context(), driverID, key)
		if err == nil {
			writeJSON(w, http.StatusOK, old)
			return
		}
		if !errors.Is(err, ErrExpenseNotFound) {
			h.internal(w, r, "look up expense", err)
			return
		}
	}
	has, err := h.svc.HasJob(r.Context(), jobID, driverID)
	if err != nil {
		h.internal(w, r, "expense job lookup", err)
		return
	}
	if !has {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	file, header, err := r.FormFile("receipt")
	switch {
	case errors.Is(err, http.ErrMissingFile):
	case err != nil:
		http.Error(w, "invalid receipt", http.StatusBadRequest)
		return
	default:
		defer file.Close()
		mimeType, ext, body, isImage, err := imgsniff.Sniff(file)
		if err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		if !isImage {
			http.Error(w, "unsupported file type — expected jpeg/png/webp/gif/heic", http.StatusUnsupportedMediaType)
			return
		}
		if h.store == nil {
			http.Error(w, "object storage not configured", http.StatusServiceUnavailable)
			return
		}
		in.ReceiptKey = fmt.Sprintf("receipts/%s/%s%s", in.ID, uuid.New(), ext)
		if err := h.store.Put(r.Context(), in.ReceiptKey, body, header.Size, mimeType); err != nil {
			h.internal(w, r, "store receipt", err)
			return
		}
	}
	e, created, err := h.svc.SubmitExpense(r.Context(), in)
	if (err != nil || !created) && in.ReceiptKey != "" {
		if derr := h.store.Delete(context.WithoutCancel(r.Context()), in.ReceiptKey); derr != nil {
			h.log.WarnContext(r.Context(), "delete unused receipt", "err", derr)
		}
	}
	if err != nil {
		h.internal(w, r, "submit expense", err)
		return
	}
	code := http.StatusCreated
	if !created {
		code = http.StatusOK
	}
	writeJSON(w, code, e)
}

func (h *Handler) listExpenses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := ExpenseFilter{Status: q.Get("status")}
	switch f.Status {
	case "", ExpenseSubmitted, ExpenseApproved, ExpenseRejected:
	default:
		http.Error(w, "invalid status", http.StatusBadRequest)
		return
	}
	for _, p := range []struct {
		name string
		into **uuid.UUID
	}{{"job_id", &f.JobID}, {"driver_id", &f.DriverID}} {
		if v := q.Get(p.name); v != "" {
			id, err := uuid.Parse(v)
			if err != nil {
				http.Error(w, "invalid "+p.name, http.StatusBadRequest)
				return
			}
			*p.into = &id
		}
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	own, ok := ownDriver(w, c)
	if !ok {
		return
	}
	if own != nil {
		f.DriverID = own
	}
	cur, err := cursor.Decode(q.Get("cursor"))
	if err != nil {
		http.Error(w, "invalid cursor", http.StatusBadRequest)
		return
	}
	f.Cursor = cur
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	out, next, err := h.svc.Expenses(r.Context(), f)
	if err != nil {
		h.internal(w, r, "list expenses", err)
		return
	}
	resp := map[string]any{"expenses": out}
	if n := cursor.Encode(next); n != "" {
		resp["next_cursor"] = n
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) receipt(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	own, ok := ownDriver(w, c)
	if !ok {
		return
	}
	e, err := h.svc.Expense(r.Context(), id)
	if errors.Is(err, ErrExpenseNotFound) || (err == nil && own != nil && e.DriverID != *own) ||
		(err == nil && e.ReceiptKey == "") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.internal(w, r, "get expense", err)
		return
	}
	if h.store == nil {
		http.Error(w, "object storage not configured", http.StatusServiceUnavailable)
		return
	}
	rc, contentType, size, err := h.store.Get(r.Context(), e.ReceiptKey)
	if err != nil {
		h.internal(w, r, "get receipt", err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.Copy(w, rc)
}

func (h *Handler) approveExpense(w http.ResponseWriter, r *http.Request) {
	h.decideExpense(w, r, true)
}

func (h *Handler) rejectExpense(w http.ResponseWriter, r *http.Request) {
	h.decideExpense(w, r, false)
}

func (h *Handler) decideExpense(w http.ResponseWriter, r *http.Request, approve bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	note := strings.TrimSpace(body.Note)
	if utf8.RuneCountInString(note) > maxExpenseNote {
		http.Error(w, "note must be at most 500 characters", http.StatusBadRequest)
		return
	}
	if !approve && note == "" {
		http.Error(w, "note required", http.StatusBadRequest)
		return
	}
	by := ""
	if c, _ := auth.ClaimsFromContext(r.Context()); c != nil {
		by = c.Subject
	}
	var e Expense
	if approve {
		e, err = h.svc.ApproveExpense(r.Context(), id, note, by)
	} else {
		e, err = h.svc.RejectExpense(r.Context(), id, note, by)
	}
	switch {
	case errors.Is(err, ErrExpenseNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrDecided), errors.Is(err, ErrPayoutSent):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		h.internal(w, r, "decide expense", err)
	default:
		writeJSON(w, http.StatusOK, e)
	}
}

// statement reads the request of either settlement route. A driver always gets
// their own, whatever driver_id says.
func (h *Handler) statement(w http.ResponseWriter, r *http.Request) (Settlement, bool) {
	c, _ := auth.ClaimsFromContext(r.Context())
	own, ok := ownDriver(w, c)
	if !ok {
		return Settlement{}, false
	}
	q := r.URL.Query()
	if own == nil {
		id, err := uuid.Parse(q.Get("driver_id"))
		if err != nil {
			http.Error(w, "driver_id required", http.StatusBadRequest)
			return Settlement{}, false
		}
		own = &id
	}
	zone := h.zone
	if zone == nil {
		zone = time.UTC
	}
	p, msg := parsePeriod(q.Get("from"), q.Get("to"), zone)
	if msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return Settlement{}, false
	}
	s, err := h.svc.Settlement(r.Context(), *own, p)
	if err != nil {
		h.internal(w, r, "settlement", err)
		return Settlement{}, false
	}
	return s, true
}

func (h *Handler) settlement(w http.ResponseWriter, r *http.Request) {
	if s, ok := h.statement(w, r); ok {
		writeJSON(w, http.StatusOK, s)
	}
}

func (h *Handler) settlementPDF(w http.ResponseWriter, r *http.Request) {
	s, ok := h.statement(w, r)
	if !ok {
		return
	}
	body, err := settlementPDF(s)
	if err != nil {
		h.internal(w, r, "settlement pdf", err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="settlement_%s_%s.pdf"`, s.From, s.To))
	_, _ = w.Write(body)
}

func (h *Handler) addAdjustment(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DriverID    uuid.UUID `json:"driver_id"`
		AmountCents int64     `json:"amount_cents"`
		Reason      string    `json:"reason"`
		Date        string    `json:"date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.DriverID == uuid.Nil {
		http.Error(w, "driver_id, amount_cents, reason and date required", http.StatusBadRequest)
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if msg := invalidAdjustment(in.AmountCents, in.Reason, in.Date); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	by := ""
	if c, _ := auth.ClaimsFromContext(r.Context()); c != nil {
		by = c.Subject
	}
	a, err := h.svc.AddAdjustment(r.Context(), Adjustment{
		DriverID: in.DriverID, AmountCents: in.AmountCents, Reason: in.Reason, Date: in.Date,
	}, by)
	if err != nil {
		h.internal(w, r, "add adjustment", err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}
