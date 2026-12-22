package tickets

import (
	"bytes"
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
func driverOwns(r *http.Request, ticketDriverID uuid.UUID) bool {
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
	return sub == ticketDriverID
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
	if auth.HasRole(c, "driver") && sub == t.DriverID {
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

	if h.svc.ObjectStore() != nil {
		// Build photo URLs using the request's own host so the URL is
		// reachable by whichever client made the call:
		//   iOS sim   → localhost:8082
		//   Android   → 10.0.2.2:8082
		//   browser   → localhost:8082 (Vite proxy /api/tickets/* → :8082)
		// X-Forwarded-Proto/Host are honored when behind a gateway.
		scheme := "http"
		if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
			scheme = proto
		} else if r.TLS != nil {
			scheme = "https"
		}
		host := r.Host
		if fh := r.Header.Get("X-Forwarded-Host"); fh != "" {
			host = fh
		}
		urls := make([]string, 0, len(t.PhotoKeys))
		for i := range t.PhotoKeys {
			urls = append(urls, fmt.Sprintf("%s://%s/tickets/%s/photos/%d", scheme, host, t.ID, i))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ticket":     t,
			"photo_urls": urls,
		})
		return
	}
	writeJSON(w, http.StatusOK, t)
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
	if !driverOwns(r, owner.DriverID) {
		http.Error(w, "not found", http.StatusNotFound)
		return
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
	peek := make([]byte, 512)
	n, readErr := io.ReadFull(file, peek)
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		h.log.ErrorContext(r.Context(), "read photo for sniff", "err", readErr)
		http.Error(w, "read failed", http.StatusBadRequest)
		return
	}
	peek = peek[:n]
	detectedType, ok := detectImageMIME(peek)
	if !ok {
		http.Error(w, "unsupported file type — expected jpeg/png/webp/gif/heic", http.StatusUnsupportedMediaType)
		return
	}

	// Use the sniffed extension for the storage key — drops attacker
	// control over the suffix while keeping URLs / Content-Disposition
	// guessable for legitimate clients.
	ext := extForMIME(detectedType)
	key := fmt.Sprintf("tickets/%s/%s%s", id, uuid.New(), ext)

	// Re-stitch the peek buffer in front of the remaining stream so
	// the upload sees the full original bytes.
	body := io.MultiReader(bytes.NewReader(peek), file)

	if err := h.svc.ObjectStore().Put(r.Context(), key, body, header.Size, detectedType); err != nil {
		h.log.ErrorContext(r.Context(), "put object", "err", err)
		http.Error(w, "upload failed", http.StatusInternalServerError)
		return
	}
	t, err := h.svc.AppendPhoto(r.Context(), id, key)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "append photo", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ticket": t, "key": key})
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
	if !driverOwns(r, owner.DriverID) {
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
		h.log.ErrorContext(r.Context(), "complete ticket", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, t)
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
		writeJSON(w, http.StatusOK, owner)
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
	writeJSON(w, http.StatusOK, t)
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

// detectImageMIME runs http.DetectContentType on the leading bytes of
// the upload AND a manual HEIC/HEIF brand check the stdlib lacks. The
// allow-list is the formats real driver phones actually produce:
// JPEG/PNG/WebP/GIF on Android, HEIC/HEIF on iOS.
func detectImageMIME(peek []byte) (string, bool) {
	switch t := http.DetectContentType(peek); t {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return t, true
	}
	if heicBrand(peek) {
		return "image/heic", true
	}
	return "", false
}

// heicBrand recognises the ISO BMFF "ftyp" box and the brand codes
// HEIC files declare. Real-world iPhones emit "heic" / "heix" /
// "mif1" most commonly; the full list catches HEVC + multi-image
// variants too.
func heicBrand(peek []byte) bool {
	if len(peek) < 12 {
		return false
	}
	if string(peek[4:8]) != "ftyp" {
		return false
	}
	switch string(peek[8:12]) {
	case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
		return true
	}
	return false
}

// extForMIME maps the SNIFFED type back to a filename suffix used for
// the MinIO object key. Sniffed (not client-supplied) so an attacker
// can't smuggle ".php" or ".html" past the storage layer.
func extForMIME(mime string) string {
	switch mime {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/heic", "image/heif":
		return ".heic"
	}
	return ""
}
