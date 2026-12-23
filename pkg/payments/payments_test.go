package payments

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCentsRoundsOnce(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want int64
	}{
		{0.1 + 0.2, 30}, {0.29, 29}, {0.57, 57}, {1.01, 101}, {19.99, 1999},
		{1234567.89, 123456789}, {9_999_999_999.99, 999_999_999_999}, {0, 0}, {0.004, 0},
	} {
		if got := Cents(c.in); got != c.want {
			t.Errorf("Cents(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}

// The test vector published in tools/bank-sim/README.md.
func TestVerify(t *testing.T) {
	const secret = "whsec_test_vector_not_secret"
	body := `{"event_id":"evt_test","type":"transfer.settled"}`
	header := "t=1700000000,v1=93e00efb1b0e84f89e9ef7bac18e8f84241ff9297aa4e1db6063fc701cc68998"
	at := time.Unix(1700000000, 0)
	if got := Sign(secret, at, []byte(body)); got != header {
		t.Fatalf("Sign = %s", got)
	}
	for _, c := range []struct {
		name, secret, header, body string
		now                        time.Time
		ok                         bool
	}{
		{"vector", secret, header, body, at, true},
		{"5 minutes late", secret, header, body, at.Add(5 * time.Minute), true},
		{"5 minutes early", secret, header, body, at.Add(-5 * time.Minute), true},
		{"too old", secret, header, body, at.Add(5*time.Minute + time.Second), false},
		{"from the future", secret, header, body, at.Add(-5*time.Minute - time.Second), false},
		{"changed body", secret, header, body + " ", at, false},
		{"wrong secret", "other", header, body, at, false},
		{"empty secret", "", header, body, at, false},
		{"changed time", secret, strings.Replace(header, "t=1700000000", "t=1700000001", 1), body, at, false},
		{"truncated mac", secret, header[:len(header)-2], body, at, false},
		{"not hex", secret, "t=1700000000,v1=zz", body, at, false},
		{"no version", secret, "t=1700000000", body, at, false},
		{"empty", secret, "", body, at, false},
	} {
		if err := Verify(c.secret, c.header, []byte(c.body), c.now); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestConfigFromEnv(t *testing.T) {
	sim := map[string]string{"PAYMENT_PROVIDER": "sim", "INSECURE_ALLOW_SIM_BANK": "true",
		"BANK_API_KEY": "k", "BANK_WEBHOOK_SECRET": "s"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for key, val := range sim {
			m[key] = val
		}
		m[k] = v
		return m
	}
	for _, c := range []struct {
		name     string
		env      map[string]string
		provider string // empty means refused
	}{
		{"default", map[string]string{}, ProviderNone},
		{"none ignores the rest", map[string]string{"PAYMENT_PROVIDER": "none", "BANK_URL": "::"}, ProviderNone},
		{"sim", sim, ProviderSim},
		{"sim not allowed", with("INSECURE_ALLOW_SIM_BANK", ""), ""},
		{"sim allowed=false", with("INSECURE_ALLOW_SIM_BANK", "false"), ""},
		{"no key", with("BANK_API_KEY", ""), ""},
		{"no secret", with("BANK_WEBHOOK_SECRET", ""), ""},
		{"bad url", with("BANK_URL", "bank"), ""},
		{"bad interval", with("PAYMENT_POLL_INTERVAL", "0s"), ""},
		{"unknown provider", map[string]string{"PAYMENT_PROVIDER": "stripe"}, ""},
	} {
		got, err := ConfigFromEnv(func(k string) string { return c.env[k] })
		if (err == nil) != (c.provider != "") || got.Provider != c.provider {
			t.Errorf("%s: provider %q, err %v", c.name, got.Provider, err)
		}
		if err == nil && (got.NewProvider() != nil) != (c.provider == ProviderSim) {
			t.Errorf("%s: unexpected provider value", c.name)
		}
	}
}

func TestReferenceRoundTrip(t *testing.T) {
	s, p := uuid.New(), uuid.New()
	kind, s2, p2, err := ParseReference(Reference("payout", s, p))
	if err != nil || kind != "payout" || s2 != s || p2 != p {
		t.Fatalf("got %s %s %s %v", kind, s2, p2, err)
	}
	for _, bad := range []string{"", "payout", "payout:x:y", "a:b:c:d"} {
		if _, _, _, err := ParseReference(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSimClient(t *testing.T) {
	var created bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/accounts":
			list := []account{}
			if r.URL.Query().Get("owner_ref") == "seeded" || created {
				list = append(list, account{ID: "acct_1", Kind: "customer"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"accounts": list})
		case r.URL.Path == "/v1/accounts":
			// Someone else opened it first, with another name.
			created = true
			w.WriteHeader(http.StatusConflict)
		case r.URL.Path == "/v1/transfers":
			switch r.Header.Get("Idempotency-Key") {
			case "bad":
				w.WriteHeader(http.StatusBadRequest)
			case "used":
				w.WriteHeader(http.StatusConflict)
			case "down":
				w.WriteHeader(http.StatusServiceUnavailable)
			default:
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"notice":"SIMULATED","id":"trf_1","amount_cents":5,"state":"pending"}`))
			}
		case r.URL.Path == "/v1/transfers/trf_1":
			_, _ = w.Write([]byte(`{"id":"trf_1","state":"settled"}`))
		default:
			http.Redirect(w, r, "http://example.invalid/", http.StatusFound)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := NewSimClient(srv.URL+"/", "key")

	for _, owner := range []string{"seeded", "raced"} {
		if id, err := c.EnsureAccount(ctx, "customer", owner, "n"); err != nil || id != "acct_1" {
			t.Errorf("%s account = %q, %v", owner, id, err)
		}
	}
	if tr, err := c.CreateTransfer(ctx, "ok", TransferRequest{Amount: 5}); err != nil || tr.ID != "trf_1" {
		t.Errorf("create = %+v, %v", tr, err)
	}
	for key, rejected := range map[string]bool{"bad": true, "used": false, "down": false} {
		_, err := c.CreateTransfer(ctx, key, TransferRequest{Amount: 5})
		if err == nil || errors.Is(err, ErrRejected) != rejected {
			t.Errorf("%s: err = %v, rejected want %v", key, err, rejected)
		}
	}
	if tr, err := c.Transfer(ctx, "trf_1"); err != nil || tr.State != "settled" {
		t.Errorf("get = %+v, %v", tr, err)
	}
	if _, err := c.Transfer(ctx, "trf_2"); err == nil {
		t.Error("redirect was followed or accepted")
	}
	if _, err := NewSimClient(srv.URL, "wrong").Transfer(ctx, "trf_1"); err == nil || errors.Is(err, ErrRejected) {
		t.Errorf("wrong key: %v", err)
	}
}

func TestWebhookRefusesBeforeTouchingTheDatabase(t *testing.T) {
	// The engine has no pool: reaching it would panic.
	e := NewEngine(Options{Kind: "invoice", WebhookSecret: "s"}, nil, NewSimClient("http://x", "k"), nil, nil, nil, nil)
	now := time.Now()
	body := []byte(`{"event_id":"e"}`)
	for _, c := range []struct {
		name, header string
		body         []byte
		want         int
	}{
		{"unsigned", "", body, 401},
		{"wrong secret", Sign("other", now, body), body, 401},
		{"stale", Sign("s", now.Add(-6*time.Minute), body), body, 401},
		{"not json", Sign("s", now, []byte("x")), []byte("x"), 400},
		{"no event id", Sign("s", now, []byte("{}")), []byte("{}"), 400},
		{"too large", "", []byte(strings.Repeat("a", maxWebhookBytes+1)), 400},
	} {
		req := httptest.NewRequest(http.MethodPost, "/internal/bank/webhook", strings.NewReader(string(c.body)))
		req.Header.Set(SignatureHeader, c.header)
		rec := httptest.NewRecorder()
		e.Webhook().ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, rec.Code, c.want)
		}
	}
}

func TestDisabledEngine(t *testing.T) {
	var nilEngine *Engine
	e := NewEngine(Options{Kind: "invoice"}, nil, nil, nil, nil, nil, nil)
	for _, engine := range []*Engine{nilEngine, e} {
		if engine.Enabled() {
			t.Fatal("enabled without a provider")
		}
	}
	if _, _, err := e.Start(context.Background(), uuid.New(), "", nil); !errors.Is(err, ErrDisabled) {
		t.Errorf("Start = %v", err)
	}
	if err := e.Reconcile(context.Background()); err != nil {
		t.Errorf("Reconcile = %v", err)
	}
	e.Run(context.Background()) // returns at once
}

func TestExpectedAmount(t *testing.T) {
	for body, want := range map[string]string{
		"": "none", "  \n": "none", "{}": "none", "null": "none",
		`{"expected_amount_cents":30}`: "30", `{"expected_amount_cents":0}`: "0",
		`{"expected_amount_cents":0.3}`: "error", `{"expected_amount_cents":"30"}`: "error",
		`{"expected_amount":30}`: "error", `{"expected_amount_cents":30}{}`: "error", "x": "error",
	} {
		n, err := ExpectedAmount(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		got := "none"
		if err != nil {
			got = "error"
		} else if n != nil {
			got = strconv.FormatInt(*n, 10)
		}
		if got != want {
			t.Errorf("%q: %s, want %s", body, got, want)
		}
	}
}

func TestErrorBodiesAreExact(t *testing.T) {
	for want, write := range map[string]func(http.ResponseWriter){
		`{"error":"payments unavailable"}`: WriteUnavailable,
		`{"error":"amount_changed"}`:       WriteAmountChanged,
	} {
		rec := httptest.NewRecorder()
		write(rec)
		if rec.Body.String() != want {
			t.Errorf("body = %q, want %q", rec.Body.String(), want)
		}
	}
}
