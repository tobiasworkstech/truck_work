package incidents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/imgsniff"
)

// JobDriver says who has a job now. found is false for a job that does not
// exist.
type JobDriver func(ctx context.Context, jobID uuid.UUID) (driverID *uuid.UUID, found bool, err error)

type Handler struct {
	svc       *Service
	jobDriver JobDriver
	log       *slog.Logger
}

func NewHandler(svc *Service, jobDriver JobDriver, log *slog.Logger) *Handler {
	return &Handler{svc: svc, jobDriver: jobDriver, log: log}
}

func (h *Handler) Register(mux *http.ServeMux, mw func(http.Handler) http.Handler) {
	wrap := func(roles []string, fn http.HandlerFunc) http.Handler {
		var handler http.Handler = roleGuard(roles, fn)
		if mw != nil {
			handler = mw(handler)
		}
		return handler
	}
	staff := []string{"dispatcher", "admin"}
	// Customers are let through to the reads so that they get the same 404
	// as for anything that is not theirs.
	readers := []string{"dispatcher", "admin", "driver", "customer"}
	mux.Handle("POST /jobs/{id}/incidents", wrap([]string{"dispatcher", "admin", "driver"}, h.report))
	mux.Handle("GET /jobs/{id}/incidents", wrap(readers, h.forJob))
	mux.Handle("GET /incidents/{id}/photo", wrap(readers, h.photo))
	mux.Handle("POST /incidents/{id}/resolve", wrap(staff, h.resolve))
	mux.Handle("GET /incidents", wrap(staff, h.list))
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

// mayUse reports whether the caller may read and report on a job held by
// driverID: staff, or that driver.
func mayUse(c *auth.Claims, driverID *uuid.UUID) bool {
	if c == nil || auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin") {
		return true
	}
	return auth.HasRole(c, "driver") && driverID != nil && driverID.String() == c.Subject
}

// job checks that the job exists and is the caller's to use, and returns who
// has it.
func (h *Handler) job(w http.ResponseWriter, r *http.Request, jobID uuid.UUID) (*uuid.UUID, bool) {
	driverID, found, err := h.jobDriver(r.Context(), jobID)
	if err != nil {
		h.log.ErrorContext(r.Context(), "incident job lookup", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil, false
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	if !found || !mayUse(c, driverID) {
		http.Error(w, "not found", http.StatusNotFound)
		return nil, false
	}
	return driverID, true
}

func (h *Handler) report(w http.ResponseWriter, r *http.Request) {
	jobID, ok := pathID(w, r)
	if !ok {
		return
	}
	var key uuid.UUID
	if v := r.Header.Get("Idempotency-Key"); v != "" {
		var err error
		if key, err = uuid.Parse(v); err != nil || key == uuid.Nil {
			http.Error(w, "Idempotency-Key must be a UUID", http.StatusBadRequest)
			return
		}
	}
	driverID, ok := h.job(w, r, jobID)
	if !ok {
		return
	}
	in := NewIncident{JobID: jobID, DriverID: driverID, Key: key}
	if c, _ := auth.ClaimsFromContext(r.Context()); c != nil {
		in.ReportedBy = c.Subject
	}
	if key != uuid.Nil {
		old, err := h.svc.ByKey(r.Context(), jobID, in.ReportedBy, key)
		if err == nil {
			writeJSON(w, http.StatusOK, old)
			return
		}
		if h.failed(w, r, "look up incident", ignoreNotFound(err)) {
			return
		}
	}

	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	multipart := ct == "multipart/form-data"
	if multipart {
		if err := r.ParseMultipartForm(20 << 20); err != nil {
			http.Error(w, "invalid multipart body", http.StatusBadRequest)
			return
		}
		in.Kind, in.Note = r.FormValue("kind"), r.FormValue("note")
	} else {
		var body struct {
			Kind  string `json:"kind"`
			Note  string `json:"note"`
			Photo any    `json:"photo"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		// Silently dropping a photo would lose evidence.
		if body.Photo != nil {
			http.Error(w, "send a photo as multipart/form-data", http.StatusBadRequest)
			return
		}
		in.Kind, in.Note = body.Kind, body.Note
	}
	in.Note = strings.TrimSpace(in.Note)
	if msg := invalidReport(in.Kind, in.Note); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	if multipart {
		file, header, err := r.FormFile("photo")
		switch {
		case errors.Is(err, http.ErrMissingFile):
		case err != nil:
			http.Error(w, "invalid photo", http.StatusBadRequest)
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
			in.PhotoKey, err = h.svc.PutPhoto(r.Context(), jobID, body, header.Size, mimeType, ext)
			if errors.Is(err, ErrNoStore) {
				http.Error(w, "object storage not configured", http.StatusServiceUnavailable)
				return
			}
			if h.failed(w, r, "store incident photo", err) {
				return
			}
		}
	}
	i, created, err := h.svc.Report(r.Context(), in)
	if h.failed(w, r, "report incident", err) {
		return
	}
	code := http.StatusCreated
	if !created {
		code = http.StatusOK
	}
	writeJSON(w, code, i)
}

func (h *Handler) forJob(w http.ResponseWriter, r *http.Request) {
	jobID, ok := pathID(w, r)
	if !ok {
		return
	}
	if _, ok := h.job(w, r, jobID); !ok {
		return
	}
	out, err := h.svc.ForJob(r.Context(), jobID)
	if h.failed(w, r, "list job incidents", err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incidents": out})
}

func (h *Handler) photo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	i, err := h.svc.Get(r.Context(), id)
	if h.failed(w, r, "get incident", err) {
		return
	}
	if _, ok := h.job(w, r, i.JobID); !ok {
		return
	}
	rc, contentType, size, err := h.svc.Photo(r.Context(), i)
	if h.failed(w, r, "get incident photo", err) {
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.Copy(w, rc)
}

func (h *Handler) resolve(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	body.Note = strings.TrimSpace(body.Note)
	if utf8.RuneCountInString(body.Note) > maxNote {
		http.Error(w, "note must be at most 500 characters", http.StatusBadRequest)
		return
	}
	by := ""
	if c, _ := auth.ClaimsFromContext(r.Context()); c != nil {
		by = c.Subject
	}
	i, err := h.svc.Resolve(r.Context(), id, body.Note, by)
	if h.failed(w, r, "resolve incident", err) {
		return
	}
	writeJSON(w, http.StatusOK, i)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := ListFilter{Status: q.Get("status")}
	switch f.Status {
	case "", StatusOpen, StatusResolved:
	default:
		http.Error(w, "invalid status", http.StatusBadRequest)
		return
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
	if h.failed(w, r, "list incidents", err) {
		return
	}
	resp := map[string]any{"incidents": page.Incidents}
	if next := cursor.Encode(page.Next); next != "" {
		resp["next_cursor"] = next
	}
	writeJSON(w, http.StatusOK, resp)
}

func ignoreNotFound(err error) error {
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// failed writes the response for err and reports whether there was one.
func (h *Handler) failed(w http.ResponseWriter, r *http.Request, what string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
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
