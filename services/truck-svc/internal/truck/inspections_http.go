package truck

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
)

func isStaff(c *auth.Claims) bool {
	return c == nil || auth.HasRole(c, "admin") || auth.HasRole(c, "dispatcher")
}

// callerID is the driver behind a non-staff request.
func callerID(w http.ResponseWriter, c *auth.Claims) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Subject)
	if err != nil {
		http.Error(w, "driver claim invalid", http.StatusForbidden)
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) mine(w http.ResponseWriter, r *http.Request) {
	c, _ := auth.ClaimsFromContext(r.Context())
	var driverID uuid.UUID
	if c == nil {
		// Auth off: the id comes from the query.
		id, err := uuid.Parse(r.URL.Query().Get("driver_id"))
		if err != nil {
			http.Error(w, "driver_id required", http.StatusBadRequest)
			return
		}
		driverID = id
	} else {
		id, ok := callerID(w, c)
		if !ok {
			return
		}
		driverID = id
	}
	items, err := h.svc.Mine(r.Context(), driverID)
	if err != nil {
		h.log.ErrorContext(r.Context(), "list driver trucks", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"trucks": items})
}

func (h *Handler) inspect(w http.ResponseWriter, r *http.Request) {
	truckID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	sub := Submission{TruckID: truckID}
	if v := r.Header.Get("Idempotency-Key"); v != "" {
		if sub.Key, err = uuid.Parse(v); err != nil || sub.Key == uuid.Nil {
			http.Error(w, "Idempotency-Key must be a UUID", http.StatusBadRequest)
			return
		}
	}
	var in InspectionInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if msg := in.normalise(); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	c, _ := auth.ClaimsFromContext(r.Context())
	if c != nil {
		sub.By = c.Subject
		if !isStaff(c) {
			id, ok := callerID(w, c)
			if !ok {
				return
			}
			sub.DriverID = &id
		}
	}
	i, created, err := h.svc.Inspect(r.Context(), sub, in)
	switch {
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrRetired):
		http.Error(w, "truck is retired", http.StatusConflict)
	case err != nil:
		h.log.ErrorContext(r.Context(), "record inspection", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	case created:
		writeJSON(w, http.StatusCreated, i)
	default:
		writeJSON(w, http.StatusOK, i)
	}
}

func (h *Handler) inspections(w http.ResponseWriter, r *http.Request) {
	truckID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	cur, err := cursor.Decode(r.URL.Query().Get("cursor"))
	if err != nil {
		http.Error(w, "invalid cursor", http.StatusBadRequest)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	truck, err := h.svc.Get(r.Context(), truckID)
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.log.ErrorContext(r.Context(), "get truck", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var by *string
	c, _ := auth.ClaimsFromContext(r.Context())
	if !isStaff(c) {
		if truck.DriverID == nil || *truck.DriverID != c.Subject {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		by = &c.Subject
	}
	out, next, err := h.svc.Inspections(r.Context(), truckID, by, limit, cur)
	if err != nil {
		h.log.ErrorContext(r.Context(), "list inspections", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	resp := map[string]any{"inspections": out}
	if n := cursor.Encode(next); n != "" {
		resp["next_cursor"] = n
	}
	writeJSON(w, http.StatusOK, resp)
}
