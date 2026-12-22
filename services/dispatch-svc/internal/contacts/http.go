package contacts

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

type Handler struct {
	repo          *Repo
	internalToken string
	log           *slog.Logger
}

func NewHandler(repo *Repo, internalToken string, log *slog.Logger) *Handler {
	return &Handler{repo: repo, internalToken: internalToken, log: log}
}

// Register mounts the service-to-service contacts endpoint. It is NOT
// behind the user JWT verifier — callers are other services, not
// people — so it carries its own guard: a static bearer compared in
// constant time against INTERNAL_API_TOKEN. That guard is the sole
// defense: the api-gateway proxies the whole /api/dispatch/* prefix,
// so the path IS reachable from outside — but user JWTs (any role)
// fail the static compare and read 404, indistinguishable from an
// unrouted path. Fail closed: with no token configured the route
// always 404s.
func (h *Handler) Register(mux *http.ServeMux, mw func(http.Handler) http.Handler) {
	var handler http.Handler = http.HandlerFunc(h.get)
	if mw != nil {
		handler = mw(handler)
	}
	mux.Handle("GET /internal/contacts/{sub}", handler)
}

func (h *Handler) authorized(r *http.Request) bool {
	if h.internalToken == "" {
		return false
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(got), []byte(h.internalToken)) == 1
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
		// Indistinguishable from an unrouted path — internal callers
		// know the contract; everyone else learns nothing.
		http.NotFound(w, r)
		return
	}
	sub, err := uuid.Parse(r.PathValue("sub"))
	if err != nil {
		http.Error(w, "invalid sub", http.StatusBadRequest)
		return
	}
	c, err := h.repo.Get(r.Context(), sub)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get contact", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(c)
}
