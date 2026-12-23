package payments

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// WebhookPath is served by each service itself, never through the gateway.
const WebhookPath = "POST /internal/bank/webhook"

const maxWebhookBytes = 64 << 10

type webhookEvent struct {
	ID       string   `json:"event_id"`
	Type     string   `json:"type"`
	Transfer Transfer `json:"transfer"`
}

// Webhook receives the bank's events. The signature is the only
// authentication. Any 2xx stops the bank's retries, so only a failure of ours
// answers 500.
func (e *Engine) Webhook() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBytes))
		if err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		if err := Verify(e.opt.WebhookSecret, r.Header.Get(SignatureHeader), body, time.Now()); err != nil {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		var ev webhookEvent
		if err := json.Unmarshal(body, &ev); err != nil || ev.ID == "" || len(ev.ID) > 200 {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		if err := e.Apply(r.Context(), ev.ID, ev.Transfer); err != nil {
			slog.ErrorContext(r.Context(), "apply bank webhook", "event_id", ev.ID, "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}

// ClientKey reads the optional Idempotency-Key header of a pay request.
func ClientKey(r *http.Request) (string, bool) {
	k := r.Header.Get("Idempotency-Key")
	if len(k) > 200 {
		return "", false
	}
	for _, c := range k {
		if c < 0x21 || c > 0x7e {
			return "", false
		}
	}
	return k, true
}

// ExpectedAmount reads the optional body of a pay request,
// {"expected_amount_cents": n}. An absent or empty body gives nil. Anything
// else is refused, so a misspelt field cannot pass as "nothing to check".
func ExpectedAmount(r *http.Request) (*int64, error) {
	if r.Body == nil {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var in struct {
		Expected *int64 `json:"expected_amount_cents"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data")
	}
	return in.Expected, nil
}

func writeError(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, `{"error":"`+err.Error()+`"}`)
}

// WriteUnavailable answers a pay request while no provider is configured.
func WriteUnavailable(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, ErrDisabled)
}

// WriteAmountChanged answers a pay request whose confirmed amount is stale.
func WriteAmountChanged(w http.ResponseWriter) {
	writeError(w, http.StatusConflict, ErrAmountChanged)
}
