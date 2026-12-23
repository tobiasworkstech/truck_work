// Package session keeps the gateway stateless: both the post-login
// session AND the in-flight PKCE state live in encrypted browser
// cookies. Nothing to persist server-side, nothing to share when we
// horizontally scale.
//
// Encryption is AES-256-GCM keyed off SESSION_KEY (a 32-byte secret
// from env). When the env var is missing or short we derive a key
// with SHA-256 — fine for dev so `make up` just works, mandatory to
// override in any non-dev deployment.
package session

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// SessionCookie holds the post-login access token + claims so the
	// proxy middleware can promote it back to an Authorization header
	// when the request hits an upstream.
	SessionCookie = "tw_session"

	// RefreshCookie holds the refresh token, apart from SessionCookie so
	// that neither outgrows the browser's per-cookie limit.
	RefreshCookie = "tw_refresh"

	// maxCookieValue is what browsers still store; longer values are
	// silently dropped, with the name and attributes counted in.
	maxCookieValue = 3900

	// PKCECookie carries verifier + state across the authorize → callback
	// round-trip. Short TTL — only valid while the user is on Keycloak.
	PKCECookie = "tw_pkce"
)

// Session is the payload encrypted into SessionCookie: the access token
// (promoted to a Bearer header by the session middleware) and the display
// claims used by /oauth/me. The refresh token is in its own cookie and the
// ID token is not kept: together they overflow the ~4 KB per-cookie limit.
type Session struct {
	AccessToken string    `json:"a"`
	Subject     string    `json:"s"`
	Name        string    `json:"n"`
	Email       string    `json:"e,omitempty"`
	Roles       []string  `json:"ro,omitempty"`
	ExpiresAt   time.Time `json:"x"`
	// IssuedAt and SID are empty in cookies written before refresh existed.
	IssuedAt time.Time `json:"i,omitempty"`
	SID      string    `json:"sid,omitempty"` // Keycloak session id
}

// Expired reports whether the access token is past its lifetime.
func (s Session) Expired(now time.Time) bool {
	return !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt)
}

// Refresh is the payload of RefreshCookie.
type Refresh struct {
	Token     string    `json:"r"`
	SID       string    `json:"sid"`
	ExpiresAt time.Time `json:"x"` // when Keycloak's idle or total limit ends it
}

// PKCE is the in-flight authorize-step state.
type PKCE struct {
	Verifier string `json:"v"`
	State    string `json:"s"`
	ReturnTo string `json:"r"`
}

// Codec is a cheap AES-GCM seal/open with a fixed 32-byte key.
type Codec struct {
	gcm cipher.AEAD
}

// New derives the AEAD from `secret`. Empty / short secrets get
// SHA-256'd so they still produce a 32-byte key — log a warning at
// startup and let the operator override SESSION_KEY for production.
func New(secret string) (*Codec, error) {
	key := []byte(secret)
	if len(key) != 32 {
		sum := sha256.Sum256(key)
		key = sum[:]
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Codec{gcm: gcm}, nil
}

// seal/open work on arbitrary JSON-marshalable payloads. The wire
// format is base64url(nonce ‖ ciphertext) so the result fits in a
// cookie value without further encoding.
func (c *Codec) seal(v any) (string, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := c.gcm.Seal(nonce, nonce, plain, nil)
	return base64.RawURLEncoding.EncodeToString(ct), nil
}

func (c *Codec) open(s string, v any) error {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return err
	}
	n := c.gcm.NonceSize()
	if len(raw) < n {
		return errors.New("session: ciphertext too short")
	}
	nonce, ct := raw[:n], raw[n:]
	plain, err := c.gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return fmt.Errorf("session: decrypt: %w", err)
	}
	return json.Unmarshal(plain, v)
}

// WriteSession sets the session cookie alone. MaxAge tracks the
// access-token TTL, as there is nothing to renew it with.
func (c *Codec) WriteSession(w http.ResponseWriter, s Session, secure bool) error {
	return c.write(w, SessionCookie, s, s.ExpiresAt, secure)
}

// WriteTokens sets the session and refresh cookies. Both live as long as the
// refresh token, so an expired access token can still be renewed.
func (c *Codec) WriteTokens(w http.ResponseWriter, s Session, r Refresh, secure bool) error {
	until := r.ExpiresAt
	if until.Before(s.ExpiresAt) {
		until = s.ExpiresAt
	}
	if err := c.write(w, SessionCookie, s, until, secure); err != nil {
		return err
	}
	return c.write(w, RefreshCookie, r, until, secure)
}

func (c *Codec) write(w http.ResponseWriter, name string, v any, until time.Time, secure bool) error {
	enc, err := c.seal(v)
	if err != nil {
		return err
	}
	if len(enc) > maxCookieValue {
		return fmt.Errorf("session: %s cookie is %d bytes, browsers would drop it", name, len(enc))
	}
	ttl := time.Until(until)
	if ttl <= 0 {
		ttl = time.Hour // safety net — Keycloak normally returns 5-30 min
	}
	setCookie(w, name, enc, int(ttl.Seconds()), secure)
	return nil
}

func setCookie(w http.ResponseWriter, name, value string, maxAge int, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

// ReadSession returns nil, nil when the cookie is absent. Decryption
// failures (rotated key, tampered cookie) return an error so the
// caller can clear the cookie and force re-auth. An expired access
// token is returned as is: see Session.Expired.
func (c *Codec) ReadSession(r *http.Request) (*Session, error) {
	ck, err := r.Cookie(SessionCookie)
	if err != nil {
		return nil, nil
	}
	var s Session
	if err := c.open(ck.Value, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// ReadRefresh returns the refresh token that belongs to s, or nil.
func (c *Codec) ReadRefresh(r *http.Request, s Session) *Refresh {
	ck, err := r.Cookie(RefreshCookie)
	if err != nil {
		return nil
	}
	var rt Refresh
	if err := c.open(ck.Value, &rt); err != nil || rt.Token == "" || rt.SID != s.SID {
		return nil
	}
	return &rt
}

// ClearSession removes both session cookies.
func ClearSession(w http.ResponseWriter, secure bool) {
	setCookie(w, SessionCookie, "", -1, secure)
	setCookie(w, RefreshCookie, "", -1, secure)
}

// StripCookies removes the gateway's cookies from a request before it is
// forwarded: no upstream reads them, and one holds the refresh token.
func StripCookies(r *http.Request) {
	all := r.Cookies()
	if len(all) == 0 {
		return
	}
	r.Header.Del("Cookie")
	for _, ck := range all {
		if ck.Name != SessionCookie && ck.Name != RefreshCookie && ck.Name != PKCECookie {
			r.AddCookie(ck)
		}
	}
}

// WritePKCE stores verifier + state for the duration of the
// authorize redirect. 10 minutes is more than enough for a human to
// finish a Keycloak login.
func (c *Codec) WritePKCE(w http.ResponseWriter, p PKCE, secure bool) error {
	enc, err := c.seal(p)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     PKCECookie,
		Value:    enc,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})
	return nil
}

func (c *Codec) ReadPKCE(r *http.Request) (*PKCE, error) {
	ck, err := r.Cookie(PKCECookie)
	if err != nil {
		return nil, nil
	}
	var p PKCE
	if err := c.open(ck.Value, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// ClearPKCE wipes the in-flight cookie immediately after callback so
// it doesn't sit in the browser longer than necessary.
func ClearPKCE(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     PKCECookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// IsSecure decides the cookie `Secure` flag from the request URL.
// Browsers refuse `Secure` cookies over plain HTTP, so we toggle off
// in dev. In real deployments the gateway sits behind TLS and this
// flips back on automatically.
func IsSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	// Common reverse-proxy hint.
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
