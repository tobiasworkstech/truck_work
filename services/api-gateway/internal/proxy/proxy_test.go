package proxy

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A service's /internal/ routes, the bank webhook among them, must not be
// reachable through the gateway.
func TestInternalRoutesAreNotProxied(t *testing.T) {
	var hits []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
	}))
	defer up.Close()
	router, err := New([]Route{{Prefix: "/api/invoices/", Upstream: up.URL, Label: "invoice-svc"}},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		"/api/invoices/internal/bank/webhook",
		"/api/invoices/internal",
		"/api/invoices//internal/bank/webhook",
		"/api/invoices/x/../internal/bank/webhook",
		"/api/invoices/./internal/bank/webhook",
		"/api/invoices/internal%2Fbank%2Fwebhook",
		"/api/invoices/%69nternal/bank/webhook",
		"/api/invoices/metrics",
		"/api/invoices/metrics/",
		"/api/invoices//metrics",
		"/api/invoices/x/../metrics",
		"/api/invoices/%6Detrics",
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, rec.Code)
		}
	}
	if len(hits) != 0 {
		t.Fatalf("upstream was reached: %v", hits)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/invoices/invoices/internal", nil))
	if rec.Code != http.StatusOK || len(hits) != 1 {
		t.Fatalf("ordinary path: %d, hits %v", rec.Code, hits)
	}
}
