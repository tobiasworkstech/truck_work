package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// HTTPContacts resolves user subs into channel-native addresses by
// calling dispatch-svc's internal contacts endpoint (static-bearer
// guarded, never routed through the gateway). Lookup failures bubble
// up — the Processor logs them and falls back to the sub, so a missing
// contact degrades delivery, never the consumer.
type HTTPContacts struct {
	baseURL string
	token   string
	client  *http.Client
}

func NewHTTPContacts(baseURL, token string) *HTTPContacts {
	return &HTTPContacts{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		client:  &http.Client{Timeout: 5 * time.Second},
	}
}

type contactResponse struct {
	Email string `json:"email"`
	Phone string `json:"phone"`
}

func (h *HTTPContacts) fetch(ctx context.Context, sub string) (contactResponse, error) {
	var c contactResponse
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.baseURL+"/internal/contacts/"+sub, nil)
	if err != nil {
		return c, fmt.Errorf("contacts request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	res, err := h.client.Do(req)
	if err != nil {
		return c, fmt.Errorf("contacts lookup: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return c, fmt.Errorf("contacts lookup for %s: status %d", sub, res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(&c); err != nil {
		return c, fmt.Errorf("contacts decode: %w", err)
	}
	return c, nil
}

func (h *HTTPContacts) EmailFor(ctx context.Context, sub string) (string, error) {
	c, err := h.fetch(ctx, sub)
	if err != nil {
		return "", err
	}
	if c.Email == "" {
		return "", fmt.Errorf("no email on file for %s", sub)
	}
	return c.Email, nil
}

func (h *HTTPContacts) PhoneFor(ctx context.Context, sub string) (string, error) {
	c, err := h.fetch(ctx, sub)
	if err != nil {
		return "", err
	}
	if c.Phone == "" {
		return "", fmt.Errorf("no phone on file for %s", sub)
	}
	return c.Phone, nil
}

// PushTokenFor stays unresolved until mobile device registration ships
// — the Processor falls back to the user sub and the FCM provider
// treats a non-token recipient as terminal.
func (h *HTTPContacts) PushTokenFor(_ context.Context, sub string) (string, error) {
	return "", fmt.Errorf("push tokens not implemented (sub %s)", sub)
}
