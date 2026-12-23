package tickets

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

// view is t as the caller may read it: what was written in a review is for the
// owning customer and staff.
func view(r *http.Request, t Ticket) Ticket {
	c, _ := auth.ClaimsFromContext(r.Context())
	if c == nil || auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin") {
		return t
	}
	if auth.HasRole(c, "customer") && t.CustomerID != nil && t.CustomerID.String() == c.Subject {
		return t
	}
	t.hideReview()
	return t
}

// reviewer is the customer acting, nil with auth off.
func reviewer(w http.ResponseWriter, r *http.Request) (*uuid.UUID, bool) {
	c, _ := auth.ClaimsFromContext(r.Context())
	if c == nil {
		return nil, true
	}
	id, err := uuid.Parse(c.Subject)
	if err != nil {
		http.Error(w, "claim invalid", http.StatusForbidden)
		return nil, false
	}
	return &id, true
}

func (h *Handler) reviewed(w http.ResponseWriter, r *http.Request, t Ticket, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrNotCompleted), errors.Is(err, ErrReviewState):
		http.Error(w, err.Error(), http.StatusConflict)
	case err != nil:
		h.log.ErrorContext(r.Context(), "review ticket", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusOK, view(r, t))
	}
}

func (h *Handler) confirm(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	customer, ok := reviewer(w, r)
	if !ok {
		return
	}
	t, err := h.svc.Confirm(r.Context(), id, customer)
	h.reviewed(w, r, t, err)
}

func (h *Handler) dispute(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	reason, ok := reviewText(body.Reason)
	if !ok {
		http.Error(w, "reason required, at most 500 characters", http.StatusBadRequest)
		return
	}
	customer, ok := reviewer(w, r)
	if !ok {
		return
	}
	t, err := h.svc.Dispute(r.Context(), id, customer, reason)
	h.reviewed(w, r, t, err)
}

func (h *Handler) resolve(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var body struct {
		Note    string `json:"note"`
		Outcome string `json:"outcome"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	note, ok := reviewText(body.Note)
	if !ok {
		http.Error(w, "note required, at most 500 characters", http.StatusBadRequest)
		return
	}
	if !validOutcome(body.Outcome) {
		http.Error(w, "outcome must be upheld, adjusted or declined", http.StatusBadRequest)
		return
	}
	t, err := h.svc.Resolve(r.Context(), id, note, body.Outcome)
	h.reviewed(w, r, t, err)
}
