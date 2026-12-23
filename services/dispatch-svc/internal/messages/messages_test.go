package messages

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

func TestClean(t *testing.T) {
	for in, ok := range map[string]bool{
		"hello": true, "  x  ": true, strings.Repeat("é", 1000): true,
		"": false, " \n ": false, strings.Repeat("x", 1001): false, "a\x00b": false, "\xff": false,
	} {
		if _, got := clean(in); got != ok {
			t.Errorf("%.20q = %v, want %v", in, got, ok)
		}
	}
}

// The store is nil: every case must be refused before it is reached.
func TestMessageRoutesRBAC(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	const job = "/jobs/11111111-1111-1111-1111-111111111111/messages"
	for _, c := range []struct {
		method, path, token, key, body string
		want                           int
	}{
		{"GET", job, "", "", "", 401},
		{"POST", job, "", "", "{}", 401},
		{"POST", job + "/read", "", "", "", 401},
		{"GET", job, "truckwork-dev-customer", "", "", 404},
		{"POST", job, "truckwork-dev-customer", "", `{"text":"x"}`, 404},
		{"POST", job + "/read", "truckwork-dev-customer", "", "", 404},
		{"GET", "/jobs/nope/messages", "truckwork-dev-driver", "", "", 400},
		{"GET", job + "?cursor=%25", "truckwork-dev-admin", "", "", 400},
		{"POST", job, "truckwork-dev-driver", "", `{"text":"  "}`, 400},
		{"POST", job, "truckwork-dev-admin", "abc", `{"text":"x"}`, 400},
		{"POST", job, "truckwork-dev-admin", "", `nope`, 400},
	} {
		req, err := http.NewRequestWithContext(context.Background(), c.method, srv.URL+c.path, strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		if c.key != "" {
			req.Header.Set("Idempotency-Key", c.key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s %s %s = %d, want %d", c.token, c.method, c.path, resp.StatusCode, c.want)
		}
	}
}
