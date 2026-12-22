package contacts

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newTestServer wires the real Handler with a nil Repo: every case
// below must short-circuit on the static-bearer guard (or sub parsing)
// before any DB access — a guard regression panics on the nil Repo.
func newTestServer(internalToken string) *httptest.Server {
	h := NewHandler(nil, internalToken, testLogger())
	mux := http.NewServeMux()
	h.Register(mux, nil)
	return httptest.NewServer(mux)
}

func get(t *testing.T, srv *httptest.Server, path, bearer string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

const subPath = "/internal/contacts/22222222-2222-2222-2222-222222222222"

// Fail closed: with no token configured the endpoint must 404 even for
// a caller presenting (any) bearer — there is nothing to compare
// against, so nothing may be served.
func TestNoConfiguredTokenDisablesEndpoint(t *testing.T) {
	srv := newTestServer("")
	defer srv.Close()
	for _, bearer := range []string{"", "anything", "truckwork-internal-dev"} {
		if code := get(t, srv, subPath, bearer); code != http.StatusNotFound {
			t.Errorf("bearer %q with no configured token = %d, want 404", bearer, code)
		}
	}
}

func TestWrongOrMissingBearerIs404(t *testing.T) {
	srv := newTestServer("s3cret")
	defer srv.Close()
	// (no trailing-whitespace case: HTTP header parsing strips OWS, so
	// "s3cret " arrives as the valid token — not a useful rejection test)
	// "truckwork-dev-admin" matters: the gateway proxies this path, so a
	// user JWT reaching it must read 404 — only the internal bearer passes.
	for _, bearer := range []string{"", "wrong", "s3cretX", "S3CRET", "truckwork-dev-admin"} {
		if code := get(t, srv, subPath, bearer); code != http.StatusNotFound {
			t.Errorf("bearer %q = %d, want 404", bearer, code)
		}
	}
}

// Right token, malformed sub: rejected after the guard but before the
// repo (nil Repo would panic otherwise).
func TestBadSubIs400(t *testing.T) {
	srv := newTestServer("s3cret")
	defer srv.Close()
	if code := get(t, srv, "/internal/contacts/not-a-uuid", "s3cret"); code != http.StatusBadRequest {
		t.Errorf("bad sub = %d, want 400", code)
	}
}
