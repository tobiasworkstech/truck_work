package auth

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHasRole(t *testing.T) {
	c := &Claims{}
	c.RealmAccess.Roles = []string{"driver", "customer"}

	if !HasRole(c, "driver") {
		t.Error("HasRole(driver) = false, want true")
	}
	if HasRole(c, "admin") {
		t.Error("HasRole(admin) = true, want false")
	}
	if HasRole(nil, "driver") {
		t.Error("HasRole(nil, ...) = true, want false")
	}
}

func TestParseAccessToken(t *testing.T) {
	claims := Claims{Subject: "abc", Email: "a@b.c", PreferredName: "A B"}
	claims.RealmAccess.Roles = []string{"admin"}
	payload, _ := json.Marshal(claims)
	tok := "header." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"

	got, err := ParseAccessToken(tok)
	if err != nil {
		t.Fatalf("ParseAccessToken returned error: %v", err)
	}
	if got.Subject != "abc" || !HasRole(got, "admin") {
		t.Errorf("ParseAccessToken decoded = %+v, want sub=abc role=admin", got)
	}
}

func TestParseAccessTokenRejectsMalformed(t *testing.T) {
	for _, tok := range []string{"not-a-jwt", "only.two", "header.!!!notbase64!!!.sig"} {
		if _, err := ParseAccessToken(tok); err == nil {
			t.Errorf("ParseAccessToken(%q) = nil error, want error", tok)
		}
	}
}

func TestDevClaimsPersonas(t *testing.T) {
	cases := []struct {
		token    string
		wantSub  string
		wantRole string
	}{
		{"truckwork-dev-admin", "00000000-0000-0000-0000-000000000001", "admin"},
		{"truckwork-dev-driver", "22222222-2222-2222-2222-222222222222", "driver"},
		{"truckwork-dev-driver-bob", "22222222-2222-2222-2222-222222222222", "driver"},
		{"truckwork-dev-driver-joe", "55555555-5555-5555-5555-555555555555", "driver"},
		{"truckwork-dev-customer", "11111111-1111-1111-1111-111111111111", "customer"},
	}
	for _, tc := range cases {
		t.Run(tc.token, func(t *testing.T) {
			c, ok := devClaims(tc.token)
			if !ok {
				t.Fatalf("devClaims(%q) ok = false, want true", tc.token)
			}
			if c.Subject != tc.wantSub {
				t.Errorf("subject = %q, want %q", c.Subject, tc.wantSub)
			}
			if !HasRole(c, tc.wantRole) {
				t.Errorf("missing expected role %q in %v", tc.wantRole, c.RealmAccess.Roles)
			}
		})
	}
}

func TestDevClaimsUnknownTokenRejected(t *testing.T) {
	if _, ok := devClaims("some-random-token"); ok {
		t.Error("devClaims(unknown) ok = true, want false")
	}
}

// Exercises the full Middleware path with the dev verifier: a known dev
// token must reach the wrapped handler with claims injected; an unknown
// token and a missing bearer must both 401 before reaching it.
func TestMiddlewareDevLogin(t *testing.T) {
	v := NewDevVerifier()

	var reachedWith *Claims
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := ClaimsFromContext(r.Context())
		reachedWith = c
		w.WriteHeader(http.StatusOK)
	})
	handler := v.Middleware(next)

	t.Run("valid dev token", func(t *testing.T) {
		reachedWith = nil
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer truckwork-dev-admin")
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if reachedWith == nil || !HasRole(reachedWith, "admin") {
			t.Fatalf("handler reached with claims = %+v, want admin", reachedWith)
		}
	})

	t.Run("unknown token rejected", func(t *testing.T) {
		reachedWith = nil
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer not-a-real-token")
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		if reachedWith != nil {
			t.Error("handler was reached despite invalid token")
		}
	})

	t.Run("missing bearer rejected", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})
}
