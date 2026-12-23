package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// FCM delivers push notifications via Firebase Cloud Messaging's HTTP
// API. baseURL is a seam: production uses https://fcm.googleapis.com,
// tests and local stacks point it at an httptest fake. The To field of
// the Message must be a device registration token — Contacts resolves
// it; until device registration ships, the resolver returns the user
// sub and FCM treats it as terminal (logged, dropped).
type FCM struct {
	baseURL   string
	serverKey string
	client    *http.Client
	log       *slog.Logger
}

func NewFCM(baseURL, serverKey string, log *slog.Logger) *FCM {
	return &FCM{
		baseURL:   strings.TrimRight(baseURL, "/"),
		serverKey: serverKey,
		client:    &http.Client{Timeout: 10 * time.Second},
		log:       log,
	}
}

func (f *FCM) Send(ctx context.Context, m Message) error {
	payload, err := json.Marshal(map[string]any{
		"to": m.To,
		"notification": map[string]string{
			"title": m.Subject,
			"body":  m.Body,
		},
	})
	if err != nil {
		return fmt.Errorf("fcm payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.baseURL+"/fcm/send", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("fcm request: %w", err)
	}
	req.Header.Set("Authorization", "key="+f.serverKey)
	req.Header.Set("Content-Type", "application/json")

	res, err := f.client.Do(req)
	if err != nil {
		return fmt.Errorf("fcm send: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 2048))

	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode >= 400 && res.StatusCode < 500:
		f.log.Warn("fcm: terminal rejection; dropping",
			"status", res.StatusCode, "user_sub", m.UserSub, "response", string(body))
		return nil
	default:
		return fmt.Errorf("fcm send: status %d: %s", res.StatusCode, string(body))
	}
}
