package tickets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/imgsniff"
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
	mux.Handle("GET /tickets", wrap([]string{"dispatcher", "admin", "driver", "customer"}, h.list))
	mux.Handle("GET /tickets/{id}", wrap([]string{"dispatcher", "admin", "driver", "customer"}, h.get))
	mux.Handle("POST /tickets/{id}/photo", wrap([]string{"driver", "dispatcher", "admin"}, h.uploadPhoto))
	mux.Handle("GET /tickets/{id}/photos/{index}", wrap([]string{"dispatcher", "admin", "driver", "customer"}, h.getPhoto))
	mux.Handle("POST /tickets/{id}/complete", wrap([]string{"driver", "dispatcher", "admin"}, h.complete))
	// PATCH lets drivers + admins persist notes mid-trip without
	// closing the ticket; the existing /complete endpoint still
	// stamps notes on close for backward compat with older clients.
	mux.Handle("PATCH /tickets/{id}", wrap([]string{"driver", "dispatcher", "admin"}, h.update))
	mux.Handle("POST /tickets/{id}/confirm", wrap([]string{"customer"}, h.confirm))
	mux.Handle("POST /tickets/{id}/dispute", wrap([]string{"customer"}, h.dispute))
	mux.Handle("POST /tickets/{id}/resolve", wrap([]string{"dispatcher", "admin"}, h.resolve))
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

// driverOwns returns true when the caller is staff (admin/dispatcher) OR
// when the caller is a driver whose JWT subject matches the ticket's driver_id.
// When auth is off (no claims) it returns true so dev flows keep working.
func driverOwns(r *http.Request, t Ticket) bool {
	c, _ := auth.ClaimsFromContext(r.Context())
	if c == nil {
		return true
	}
	if auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin") {
		return true
	}
	if !auth.HasRole(c, "driver") {
		return false
	}
	sub, err := uuid.Parse(c.Subject)
	if err != nil {
		return false
	}
	return sub == t.DriverID && !t.DriverReleased
}

// callerOwns is the read-side analogue of driverOwns that also recognises
// customer-role JWTs — used for GET routes the customer needs (ticket detail,
// photo bytes). Drivers and customers can both see their own tickets; staff
// see everything; auth-off is permissive.
func callerOwns(r *http.Request, t Ticket) bool {
	c, _ := auth.ClaimsFromContext(r.Context())
	if c == nil {
		return true
	}
	if auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin") {
		return true
	}
	sub, err := uuid.Parse(c.Subject)
	if err != nil {
		return false
	}
	if auth.HasRole(c, "driver") && sub == t.DriverID && !t.DriverReleased {
		return true
	}
	if auth.HasRole(c, "customer") && t.CustomerID != nil && sub == *t.CustomerID {
		return true
	}
	return false
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := ListFilter{Status: Status(q.Get("status"))}
	if d := q.Get("driver_id"); d != "" {
		id, err := uuid.Parse(d)
		if err != nil {
			http.Error(w, "invalid driver_id", http.StatusBadRequest)
			return
		}
		f.DriverID = &id
	}
	if j := q.Get("job_id"); j != "" {
		id, err := uuid.Parse(j)
		if err != nil {
			http.Error(w, "invalid job_id", http.StatusBadRequest)
			return
		}
		f.JobID = &id
	}
	if cid := q.Get("customer_id"); cid != "" {
		id, err := uuid.Parse(cid)
		if err != nil {
			http.Error(w, "invalid customer_id", http.StatusBadRequest)
			return
		}
		f.CustomerID = &id
	}
	if f.Status != "" && !f.Status.Valid() {
		http.Error(w, "invalid status", http.StatusBadRequest)
		return
	}
	switch f.ReviewStatus = q.Get("review_status"); f.ReviewStatus {
	case "", ReviewNone, ReviewConfirmed, ReviewDisputed, ReviewResolved:
	default:
		http.Error(w, "invalid review_status", http.StatusBadRequest)
		return
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	if c != nil && !auth.HasRole(c, "dispatcher") && !auth.HasRole(c, "admin") {
		uid, err := uuid.Parse(c.Subject)
		if err != nil {
			http.Error(w, "claim invalid", http.StatusForbidden)
			return
		}
		// Drivers see only their own tickets; customers see only theirs.
		// Server-side scoping — ignore any client-side hint to broaden.
		if auth.HasRole(c, "driver") {
			f.DriverID = &uid
			f.CustomerID = nil
		} else if auth.HasRole(c, "customer") {
			f.CustomerID = &uid
			f.DriverID = nil
		}
	}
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
		h.log.ErrorContext(r.Context(), "list tickets", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	for i := range page.Tickets {
		page.Tickets[i] = view(r, page.Tickets[i])
	}
	resp := map[string]any{"tickets": page.Tickets}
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
	t, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get ticket", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Drivers and customers may only see their own tickets — return 404 to
	// avoid leaking the fact that another party's ticket exists with this id.
	if !callerOwns(r, t) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	t = view(r, t)
	if h.svc.ObjectStore() != nil {
		urls := photoURLs(t)
		writeJSON(w, http.StatusOK, map[string]any{
			"ticket":     t,
			"photo_urls": urls,
		})
		return
	}
	writeJSON(w, http.StatusOK, view(r, t))
}

func (h *Handler) uploadPhoto(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	// Verify the caller owns this ticket (driver subject match) or is staff.
	owner, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get ticket for ownership check", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !driverOwns(r, owner) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// A repeat of an upload that already succeeded appends nothing.
	var idemKey uuid.UUID
	if v := r.Header.Get("Idempotency-Key"); v != "" {
		idemKey, err = uuid.Parse(v)
		if err != nil || idemKey == uuid.Nil {
			http.Error(w, "Idempotency-Key must be a UUID", http.StatusBadRequest)
			return
		}
		stored, err := h.svc.PhotoUpload(r.Context(), id, idemKey)
		if err != nil {
			h.log.ErrorContext(r.Context(), "look up photo upload", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if stored != "" {
			// Read again: owner may predate the upload that stored the key.
			t, err := h.svc.Get(r.Context(), id)
			if err != nil {
				h.log.ErrorContext(r.Context(), "get ticket", "err", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ticket": view(r, t), "key": stored})
			return
		}
	}
	if h.svc.ObjectStore() == nil {
		http.Error(w, "object storage not configured", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseMultipartForm(20 << 20); err != nil {
		http.Error(w, "invalid multipart body", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("photo")
	if err != nil {
		http.Error(w, "photo field required", http.StatusBadRequest)
		return
	}
	defer file.Close()

	// Magic-byte sniff: peek at the first 512 bytes, run
	// http.DetectContentType (+ a manual HEIC check the stdlib lacks),
	// and reject anything that isn't a real image. The client-supplied
	// Content-Type and filename are NEVER trusted for storage decisions
	// — they're metadata, not authority. Without this, MinIO ends up
	// serving arbitrary bytes back to the SPA under image/* content
	// types, which is the canonical stored-XSS / pixel-tracker /
	// drive-by setup.
	detectedType, ext, body, ok, readErr := imgsniff.Sniff(file)
	if readErr != nil {
		h.log.ErrorContext(r.Context(), "read photo for sniff", "err", readErr)
		http.Error(w, "read failed", http.StatusBadRequest)
		return
	}
	if !ok {
		http.Error(w, "unsupported file type — expected jpeg/png/webp/gif/heic", http.StatusUnsupportedMediaType)
		return
	}

	// Use the sniffed extension for the storage key — drops attacker
	// control over the suffix while keeping URLs / Content-Disposition
	// guessable for legitimate clients.
	key := fmt.Sprintf("tickets/%s/%s%s", id, uuid.New(), ext)

	if err := h.svc.ObjectStore().Put(r.Context(), key, body, header.Size, detectedType); err != nil {
		h.log.ErrorContext(r.Context(), "put object", "err", err)
		http.Error(w, "upload failed", http.StatusInternalServerError)
		return
	}
	var t Ticket
	if idemKey == uuid.Nil {
		t, err = h.svc.AppendPhoto(r.Context(), id, key)
	} else {
		var stored string
		t, stored, err = h.svc.AppendPhotoOnce(r.Context(), id, idemKey, key)
		if err == nil && stored != key {
			// A concurrent repeat won; drop the copy just uploaded.
			if err := h.svc.ObjectStore().Delete(r.Context(), key); err != nil {
				h.log.WarnContext(r.Context(), "delete duplicate photo", "err", err)
			}
			key = stored
		}
	}
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "append photo", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ticket": view(r, t), "key": key})
}

func (h *Handler) complete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	owner, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get ticket for ownership check", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !driverOwns(r, owner) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// Photo gate: a trip is closeable only after pickup + dropoff proof.
	// Two photos is the contract that fronts both the manual flow and the
	// auto-simulator; without them the customer-facing PDF would ship
	// without proof-of-delivery imagery.
	if len(owner.PhotoKeys) < 2 {
		http.Error(w,
			"need pickup and dropoff photos before closing the ticket",
			http.StatusBadRequest)
		return
	}
	var body struct {
		Notes string `json:"notes"`
	}
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
	}
	t, err := h.svc.Complete(r.Context(), id, body.Notes)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		if errors.Is(err, ErrAlreadyCompleted) {
			http.Error(w, "ticket is already completed", http.StatusConflict)
			return
		}
		h.log.ErrorContext(r.Context(), "complete ticket", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, view(r, t))
}

// update persists fields that can change without a status transition.
// Today that's just the driver's notes; if more become editable we'll
// branch on what the body carries. Reads ownership the same way
// /complete does so a driver can only touch their own ticket.
func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	owner, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "load ticket for update", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !callerOwns(r, owner) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var body struct {
		Notes *string `json:"notes,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if body.Notes == nil {
		writeJSON(w, http.StatusOK, view(r, owner))
		return
	}
	t, err := h.svc.UpdateNotes(r.Context(), id, *body.Notes)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "update notes", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, view(r, t))
}

func (h *Handler) getPhoto(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	idx, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		http.Error(w, "invalid index", http.StatusBadRequest)
		return
	}
	owner, err := h.svc.Get(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get ticket for ownership check", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !callerOwns(r, owner) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	rc, contentType, size, err := h.svc.GetPhoto(r.Context(), id, idx)
	if err != nil {
		h.log.ErrorContext(r.Context(), "get photo", "err", err)
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer rc.Close()

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// photoURLs are relative to the gateway, which is how every client reaches this
// service. Nothing from the request goes into them.
func photoURLs(t Ticket) []string {
	urls := make([]string, 0, len(t.PhotoKeys))
	for i := range t.PhotoKeys {
		urls = append(urls, fmt.Sprintf("/api/tickets/tickets/%s/photos/%d", t.ID, i))
	}
	return urls
}
