package tickets

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

func TestNextReview(t *testing.T) {
	for _, c := range []struct {
		from    string
		act     reviewAction
		to      string
		changed bool
		ok      bool
	}{
		{ReviewNone, actConfirm, ReviewConfirmed, true, true},
		{ReviewConfirmed, actConfirm, ReviewConfirmed, false, true},
		{ReviewDisputed, actConfirm, ReviewDisputed, false, false},
		{ReviewResolved, actConfirm, ReviewResolved, false, false},
		{ReviewNone, actDispute, ReviewDisputed, true, true},
		{ReviewDisputed, actDispute, ReviewDisputed, false, true},
		{ReviewConfirmed, actDispute, ReviewConfirmed, false, false},
		{ReviewResolved, actDispute, ReviewResolved, false, false},
		{ReviewDisputed, actResolve, ReviewResolved, true, true},
		{ReviewNone, actResolve, ReviewNone, false, false},
		{ReviewResolved, actResolve, ReviewResolved, false, false},
	} {
		to, changed, err := nextReview(c.from, c.act)
		if to != c.to || changed != c.changed || (err == nil) != c.ok {
			t.Errorf("%s %s = %s %v %v", c.from, c.act, to, changed, err)
		}
	}
	for o, want := range map[string]bool{"upheld": true, "adjusted": true, "declined": true, "": false, "refunded": false} {
		if validOutcome(o) != want {
			t.Errorf("outcome %q", o)
		}
	}
}

// The service is nil: every case must be refused before it is reached.
func TestReviewRoutesRBAC(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	const id = "/tickets/11111111-1111-1111-1111-111111111111"
	const (
		admin    = "truckwork-dev-admin"
		driver   = "truckwork-dev-driver"
		customer = "truckwork-dev-customer"
	)
	long := `{"reason":"` + strings.Repeat("x", 501) + `"}`
	for _, c := range []struct {
		method, path, token, body string
		want                      int
	}{
		{"POST", id + "/confirm", "", "", 401},
		{"POST", id + "/dispute", "", "{}", 401},
		{"POST", id + "/resolve", "", "{}", 401},
		{"POST", id + "/confirm", admin, "", 403},
		{"POST", id + "/confirm", driver, "", 403},
		{"POST", id + "/dispute", admin, `{"reason":"x"}`, 403},
		{"POST", id + "/dispute", driver, `{"reason":"x"}`, 403},
		{"POST", id + "/resolve", driver, `{"note":"x","outcome":"upheld"}`, 403},
		{"POST", id + "/resolve", customer, `{"note":"x","outcome":"upheld"}`, 403},
		{"POST", "/tickets/nope/confirm", customer, "", 400},
		{"POST", id + "/dispute", customer, `{"reason":" "}`, 400},
		{"POST", id + "/dispute", customer, long, 400},
		{"POST", id + "/resolve", admin, `{"note":"","outcome":"upheld"}`, 400},
		{"POST", id + "/resolve", admin, `{"note":"x","outcome":"maybe"}`, 400},
		{"GET", "/tickets?job_id=nope", admin, "", 400},
		{"GET", "/tickets?review_status=nope", customer, "", 400},
	} {
		req, err := http.NewRequest(c.method, srv.URL+c.path, strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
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
