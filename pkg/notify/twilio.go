package notify

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Twilio delivers SMS via Twilio's Messages API. baseURL is a seam:
// production uses https://api.twilio.com, tests and local stacks point
// it at an httptest fake so nothing leaves the machine.
type Twilio struct {
	baseURL    string
	accountSID string
	authToken  string
	from       string // E.164 sender
	client     *http.Client
	log        *slog.Logger
}

func NewTwilio(baseURL, accountSID, authToken, from string, log *slog.Logger) *Twilio {
	return &Twilio{
		baseURL:    strings.TrimRight(baseURL, "/"),
		accountSID: accountSID,
		authToken:  authToken,
		from:       from,
		client:     &http.Client{Timeout: 10 * time.Second},
		log:        log,
	}
}

// Send posts one SMS. Status semantics per the Provider contract:
// 2xx → delivered (nil); 4xx → terminal caller fault, logged and
// dropped so JetStream doesn't redeliver forever; 5xx/network → error
// so the consumer Naks and the message retries.
func (t *Twilio) Send(ctx context.Context, m Message) error {
	form := url.Values{
		"To":   {m.To},
		"From": {t.from},
		"Body": {m.Body},
	}
	endpoint := fmt.Sprintf("%s/2010-04-01/Accounts/%s/Messages.json", t.baseURL, t.accountSID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("twilio request: %w", err)
	}
	req.SetBasicAuth(t.accountSID, t.authToken)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	res, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("twilio send: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 2048))

	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode >= 400 && res.StatusCode < 500:
		t.log.Warn("twilio: terminal rejection; dropping",
			"status", res.StatusCode, "to", m.To, "user_sub", m.UserSub, "response", string(body))
		return nil
	default:
		return fmt.Errorf("twilio send: status %d: %s", res.StatusCode, string(body))
	}
}
