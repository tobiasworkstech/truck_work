package messages

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
)

// Store is what the handler needs of the repo.
type Store interface {
	Send(ctx context.Context, jobID uuid.UUID, v Viewer, text string, key uuid.UUID) (Message, bool, error)
	List(ctx context.Context, jobID uuid.UUID, v Viewer, limit int, cur cursor.Cursor) (Page, error)
	MarkRead(ctx context.Context, jobID uuid.UUID, v Viewer) (time.Time, error)
}

type Handler struct {
	store Store
	log   *slog.Logger
}

func NewHandler(store Store, log *slog.Logger) *Handler {
	return &Handler{store: store, log: log}
}

func (h *Handler) Register(mux *http.ServeMux, mw func(http.Handler) http.Handler) {
	wrap := func(fn func(http.ResponseWriter, *http.Request, uuid.UUID, Viewer)) http.Handler {
		var handler http.Handler = h.guard(fn)
		if mw != nil {
			handler = mw(handler)
		}
		return handler
	}
	mux.Handle("GET /jobs/{id}/messages", wrap(h.list))
	mux.Handle("POST /jobs/{id}/messages", wrap(h.send))
	mux.Handle("POST /jobs/{id}/messages/read", wrap(h.read))
}

// viewer says who the caller is here. Customers get not ok with code 404: a
// job's messages do not exist for them.
func viewer(c *auth.Claims) (Viewer, int) {
	if c == nil {
		return Viewer{}, 0
	}
	has := func(role string) bool { return auth.HasRole(c, role) }
	switch {
	case slices.ContainsFunc([]string{"dispatcher", "admin"}, has):
		return Viewer{Sub: c.Subject, Name: c.PreferredName}, 0
	case has("driver"):
		id, err := uuid.Parse(c.Subject)
		if err != nil {
			return Viewer{}, http.StatusForbidden
		}
		return Viewer{Sub: c.Subject, DriverID: &id}, 0
	case has("customer"):
		return Viewer{}, http.StatusNotFound
	}
	return Viewer{}, http.StatusForbidden
}

func (h *Handler) guard(fn func(http.ResponseWriter, *http.Request, uuid.UUID, Viewer)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, _ := auth.ClaimsFromContext(r.Context())
		v, code := viewer(c)
		switch code {
		case http.StatusNotFound:
			http.Error(w, "not found", code)
			return
		case http.StatusForbidden:
			http.Error(w, "forbidden", code)
			return
		}
		jobID, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			http.Error(w, "invalid id", http.StatusBadRequest)
			return
		}
		fn(w, r, jobID, v)
	}
}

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

func (h *Handler) list(w http.ResponseWriter, r *http.Request, jobID uuid.UUID, v Viewer) {
	cur, err := cursor.Decode(r.URL.Query().Get("cursor"))
	if err != nil {
		http.Error(w, "invalid cursor", http.StatusBadRequest)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	page, err := h.store.List(r.Context(), jobID, v, limit, cur)
	if h.failed(w, r, "list messages", err) {
		return
	}
	resp := map[string]any{"messages": page.Messages, "last_read_at": page.LastReadAt}
	if n := cursor.Encode(page.Next); n != "" {
		resp["next_cursor"] = n
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) send(w http.ResponseWriter, r *http.Request, jobID uuid.UUID, v Viewer) {
	var key uuid.UUID
	if s := r.Header.Get("Idempotency-Key"); s != "" {
		var err error
		if key, err = uuid.Parse(s); err != nil || key == uuid.Nil {
			http.Error(w, "Idempotency-Key must be a UUID", http.StatusBadRequest)
			return
		}
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	text, ok := clean(body.Text)
	if !ok {
		http.Error(w, "text must be 1 to 1000 characters", http.StatusBadRequest)
		return
	}
	m, created, err := h.store.Send(r.Context(), jobID, v, text, key)
	if h.failed(w, r, "send message", err) {
		return
	}
	code := http.StatusCreated
	if !created {
		code = http.StatusOK
		if v.DriverID != nil && m.Sender == SenderStaff {
			m.SenderName = dispatchName
		}
	}
	writeJSON(w, code, m)
}

func (h *Handler) read(w http.ResponseWriter, r *http.Request, jobID uuid.UUID, v Viewer) {
	at, err := h.store.MarkRead(r.Context(), jobID, v)
	if h.failed(w, r, "mark messages read", err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"last_read_at": at})
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
