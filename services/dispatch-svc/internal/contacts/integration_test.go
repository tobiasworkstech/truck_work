//go:build integration

// Integration tests for the contact_info projection + internal
// endpoint against a real Postgres. Gated behind the `integration`
// build tag AND TEST_DATABASE_DSN (same convention as the other
// dispatch integration tests).
package contacts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/store"
)

func newStack(t *testing.T) (*Repo, *httptest.Server, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set; skipping integration test")
	}
	ctx := context.Background()
	pool, err := pg.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewRepo(pool)
	h := NewHandler(repo, "s3cret", testLogger())
	mux := http.NewServeMux()
	h.Register(mux, nil)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return repo, srv, ctx
}

func TestIntegrationUpsertMergesWithoutErasing(t *testing.T) {
	repo, _, ctx := newStack(t)

	sub := uuid.New()
	if err := repo.Upsert(ctx, sub, "x@y.z", ""); err != nil {
		t.Fatalf("upsert email: %v", err)
	}
	// later phone capture must not erase the email (and vice versa)
	if err := repo.Upsert(ctx, sub, "", "+15550009999"); err != nil {
		t.Fatalf("upsert phone: %v", err)
	}
	c, err := repo.Get(ctx, sub)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if c.Email != "x@y.z" || c.Phone != "+15550009999" {
		t.Errorf("contact = %+v, want both fields kept", c)
	}
}

func TestIntegrationEndpointServesContact(t *testing.T) {
	repo, srv, ctx := newStack(t)

	sub := uuid.New()
	if err := repo.Upsert(ctx, sub, "carol@acme.com", "+15551112222"); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/internal/contacts/"+sub.String(), nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var c Contact
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if c.Email != "carol@acme.com" || c.Phone != "+15551112222" {
		t.Errorf("contact = %+v", c)
	}

	// unknown sub → 404 (with the right token)
	req2, _ := http.NewRequest(http.MethodGet, srv.URL+"/internal/contacts/"+uuid.NewString(), nil)
	req2.Header.Set("Authorization", "Bearer s3cret")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Errorf("unknown sub = %d, want 404", resp2.StatusCode)
	}
}

// The migration seeds the five dev personas so the local notification
// flow resolves addresses out of the box.
func TestIntegrationPersonaSeedsExist(t *testing.T) {
	repo, _, ctx := newStack(t)
	bob := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	c, err := repo.Get(ctx, bob)
	if err != nil {
		t.Fatalf("get bob: %v", err)
	}
	if c.Email != "bob@truckwork.local" {
		t.Errorf("bob email = %q", c.Email)
	}
}
