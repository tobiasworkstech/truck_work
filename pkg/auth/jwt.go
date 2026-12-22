package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

type Verifier struct {
	v        *oidc.IDTokenVerifier
	devLogin bool
}

func NewVerifier(ctx context.Context, issuer, clientID string) (*Verifier, error) {
	p, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc provider: %w", err)
	}
	cfg := &oidc.Config{ClientID: clientID, SkipClientIDCheck: clientID == ""}
	return &Verifier{v: p.Verifier(cfg)}, nil
}

func NewDevVerifier() *Verifier {
	return &Verifier{devLogin: true}
}

// ParseAccessToken base64-decodes the JWT payload (segment 2) and
// unmarshals it into Claims **without** signature verification — it's
// only safe when the token has already been verified upstream or
// when you're using the result purely for UI display (name, roles).
// We use it in api-gateway to harvest claim data from the access
// token Keycloak returned from the code exchange; that exchange
// itself proved authenticity so re-verifying here is redundant work.
func ParseAccessToken(raw string) (*Claims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) < 2 {
		return nil, errors.New("auth: token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("auth: decode payload: %w", err)
	}
	var c Claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, fmt.Errorf("auth: parse claims: %w", err)
	}
	return &c, nil
}

func (v *Verifier) EnableDevLogin() {
	v.devLogin = true
}

type Claims struct {
	Subject       string `json:"sub"`
	Email         string `json:"email"`
	PreferredName string `json:"preferred_username"`
	RealmAccess   struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

type ctxKey struct{}

func (v *Verifier) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(h, "Bearer ") {
			http.Error(w, "missing bearer token", http.StatusUnauthorized)
			return
		}
		raw := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		if v.devLogin {
			if c, ok := devClaims(raw); ok {
				ctx := context.WithValue(r.Context(), ctxKey{}, c)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}
		if v.v == nil {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
		tok, err := v.v.Verify(r.Context(), raw)
		if err != nil {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
		var c Claims
		if err := tok.Claims(&c); err != nil {
			http.Error(w, "invalid claims", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, &c)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func devClaims(token string) (*Claims, bool) {
	var c Claims
	switch token {
	case "truckwork-dev-admin":
		c.Subject = "00000000-0000-0000-0000-000000000001"
		c.Email = "admin@truckwork.local"
		c.PreferredName = "Dev Admin"
		c.RealmAccess.Roles = []string{"admin", "dispatcher"}
	case "truckwork-dev-driver", "truckwork-dev-driver-bob":
		c.Subject = "22222222-2222-2222-2222-222222222222"
		c.Email = "bob@truckwork.local"
		c.PreferredName = "Dev Driver (Bob)"
		c.RealmAccess.Roles = []string{"driver"}
	case "truckwork-dev-driver-joe":
		c.Subject = "55555555-5555-5555-5555-555555555555"
		c.Email = "joe@truckwork.local"
		c.PreferredName = "Dev Driver (Joe)"
		c.RealmAccess.Roles = []string{"driver"}
	case "truckwork-dev-driver-peter":
		c.Subject = "77777777-7777-7777-7777-777777777777"
		c.Email = "peter@truckwork.local"
		c.PreferredName = "Dev Driver (Peter)"
		c.RealmAccess.Roles = []string{"driver"}
	case "truckwork-dev-customer":
		c.Subject = "11111111-1111-1111-1111-111111111111"
		c.Email = "customer@truckwork.local"
		c.PreferredName = "Dev Customer"
		c.RealmAccess.Roles = []string{"customer"}
	default:
		return nil, false
	}
	return &c, true
}

func ClaimsFromContext(ctx context.Context) (*Claims, bool) {
	c, ok := ctx.Value(ctxKey{}).(*Claims)
	return c, ok
}

func HasRole(c *Claims, role string) bool {
	if c == nil {
		return false
	}
	for _, r := range c.RealmAccess.Roles {
		if r == role {
			return true
		}
	}
	return false
}
