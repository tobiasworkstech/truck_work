//go:build integration

package invoice

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/invoice-svc/internal/store"
)

func TestIntegrationSuggestionIsStaffOnlyAndSetsNothing(t *testing.T) {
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
	if err := store.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := NewService(NewRepo(pool), pool, events.NewPublisher(nil, pool, "invoice-svc"), audit.NewRecorder("invoice-svc"))
	const carol = "11111111-1111-1111-1111-111111111111"
	job := uuid.NewString()
	draft, err := svc.CreateFromJob(ctx, job, carol)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SuggestDetention(ctx, job, 11, 1100); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Get(ctx, draft.ID)
	if err != nil || got.Amount != 0 || got.Status != StatusDraft || *got.DetentionSuggestedCents != 1100 || *got.DetentionMinutes != 11 {
		t.Fatalf("draft = %+v, %v", got, err)
	}
	if _, err := svc.SetAmount(ctx, draft.ID, 25); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	NewHandler(svc, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, c := range []struct {
		token string
		sees  bool
	}{{"truckwork-dev-admin", true}, {"truckwork-dev-customer", false}} {
		for _, path := range []string{"/invoices/" + draft.ID.String(), "/invoices?limit=500"} {
			req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
			req.Header.Set("Authorization", "Bearer "+c.token)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode != 200 || !strings.Contains(string(body), draft.ID.String()) ||
				strings.Contains(string(body), "detention") != c.sees {
				t.Errorf("%s %s: %d sees=%v %s", c.token, path, res.StatusCode, c.sees, body)
			}
		}
	}
}
