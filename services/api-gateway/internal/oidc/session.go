package oidc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	gwsession "github.com/tobiasworkstech/truck_work/services/api-gateway/internal/session"
)

// Web sessions outlive the short access token: the gateway renews it with the
// refresh token, which stays in an encrypted HttpOnly cookie. Keycloak's own
// idle and total limits decide how long that works.
//
// Nothing is shared between replicas. Each renews on its own, which is safe
// while the realm does not revoke used refresh tokens (revokeRefreshToken is
// false). With rotation turned on, run one replica or pin browsers to one.

const (
	refreshEarly   = 60 * time.Second // at most this long before expiry
	refreshTimeout = 10 * time.Second
	// How long a request with a still valid token waits for the renewal.
	validWait = 2 * time.Second
	// A result is kept so that requests already in flight with the old cookie
	// get it too, without using the old refresh token a second time.
	keepResult = 60 * time.Second
	keepOutage = 3 * time.Second
	// How long a signed-out session is remembered on this replica.
	keepEnded = 15 * time.Minute
	// Keycloak's default idle limit, if it does not say.
	defaultRefreshTTL = 30 * time.Minute
)

// errRefused means Keycloak will not renew the session: it is over.
var errRefused = errors.New("oidc: refresh refused")

type tokenSet struct {
	access, refresh string
	issued, expires time.Time
	refreshExpires  time.Time
}

func newTokenSet(tok *oauth2.Token, now time.Time) tokenSet {
	t := tokenSet{access: tok.AccessToken, refresh: tok.RefreshToken, issued: now, expires: tok.Expiry}
	if t.expires.IsZero() {
		t.expires = now.Add(5 * time.Minute)
	}
	ttl := defaultRefreshTTL
	if v, ok := tok.Extra("refresh_expires_in").(float64); ok && v > 0 {
		ttl = time.Duration(v) * time.Second
	}
	t.refreshExpires = now.Add(ttl)
	return t
}

// refreshTokens asks Keycloak for new tokens. Only invalid_grant means the
// session is over; anything else may pass.
func (h *Handler) refreshTokens(ctx context.Context, refreshToken string) (tokenSet, error) {
	tok, err := h.OAuth2.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken}).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode == "invalid_grant" {
			return tokenSet{}, errRefused
		}
		return tokenSet{}, err
	}
	return newTokenSet(tok, time.Now()), nil
}

type flight struct {
	done chan struct{}
	// Set before done is closed, and read only after.
	tokens tokenSet
	err    error
	// Guarded by Sessions.mu; zero while running.
	until time.Time
}

// Sessions turns the cookies of a request into a usable access token.
type Sessions struct {
	codec *gwsession.Codec
	log   *slog.Logger
	// refresh is nil when there is no OIDC provider to renew with.
	refresh func(context.Context, string) (tokenSet, error)
	now     func() time.Time

	mu      sync.Mutex
	flights map[[sha256.Size]byte]*flight // by refresh token
	ended   map[string]time.Time          // by Keycloak session id
}

func NewSessions(codec *gwsession.Codec, log *slog.Logger) *Sessions {
	return &Sessions{
		codec: codec, log: log, now: time.Now,
		flights: map[[sha256.Size]byte]*flight{},
		ended:   map[string]time.Time{},
	}
}

type sessionState int

const (
	stateNone        sessionState = iota // no session cookie
	stateActive                          // use the returned access token
	stateEnded                           // the session is over; cookies are cleared
	stateUnavailable                     // token expired and Keycloak cannot be reached
)

// Resolve reads the session of a request, renewing its access token when it is
// about to expire. It writes the new cookies, or clears them, on w.
func (m *Sessions) Resolve(w http.ResponseWriter, r *http.Request) (*gwsession.Session, sessionState) {
	secure := gwsession.IsSecure(r)
	s, err := m.codec.ReadSession(r)
	if err != nil {
		m.log.WarnContext(r.Context(), "session decode", "err", err, "path", r.URL.Path)
		gwsession.ClearSession(w, secure)
		return nil, stateNone
	}
	if s == nil || s.AccessToken == "" {
		return nil, stateNone
	}
	over := func() (*gwsession.Session, sessionState) {
		gwsession.ClearSession(w, secure)
		return nil, stateEnded
	}
	if m.isEnded(s.SID) {
		return over()
	}
	now := m.now()
	if !due(s.IssuedAt, s.ExpiresAt, now) {
		return s, stateActive
	}
	valid := !s.Expired(now)
	rt := m.codec.ReadRefresh(r, *s)
	if rt == nil || m.refresh == nil {
		if valid {
			return s, stateActive
		}
		return over()
	}

	wait := refreshTimeout + time.Second
	if valid {
		wait = validWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	token := rt.Token
	// A kept result may itself be due by now: follow it to its successor.
	for hop := 0; ; hop++ {
		f := m.flight(r.Context(), token)
		select {
		case <-f.done:
		case <-timer.C:
			return pending(s, valid)
		case <-r.Context().Done():
			return pending(s, valid)
		}
		switch {
		case errors.Is(f.err, errRefused):
			return over()
		case f.err != nil:
			return pending(s, valid)
		}
		t := f.tokens
		if hop < 2 && t.refresh != "" && due(t.issued, t.expires, m.now()) {
			token = t.refresh
			continue
		}
		// Signed out while the renewal was running.
		if m.isEnded(s.SID) {
			return over()
		}
		next := *s
		next.AccessToken, next.IssuedAt, next.ExpiresAt = t.access, t.issued, t.expires
		// Roles may have changed since sign-in.
		if c, ok := tokenClaims(t.access); ok {
			next.Roles = c.RealmAccess.Roles
		}
		if t.refresh == "" {
			t.refresh, t.refreshExpires = token, rt.ExpiresAt
		}
		if err := m.codec.WriteTokens(w, next,
			gwsession.Refresh{Token: t.refresh, SID: next.SID, ExpiresAt: t.refreshExpires}, secure); err != nil {
			m.log.ErrorContext(r.Context(), "write session cookie", "err", err)
		}
		return &next, stateActive
	}
}

// pending is the answer when no new token could be had: keep using a valid one.
func pending(s *gwsession.Session, valid bool) (*gwsession.Session, sessionState) {
	if valid {
		return s, stateActive
	}
	return nil, stateUnavailable
}

// due reports whether a token is close enough to expiry to renew: a quarter of
// its lifetime, and at most refreshEarly.
func due(issued, expires, now time.Time) bool {
	if expires.IsZero() {
		return false
	}
	early := refreshEarly
	if quarter := expires.Sub(issued) / 4; !issued.IsZero() && quarter < early {
		early = quarter
	}
	return !now.Add(early).Before(expires)
}

// flight returns the renewal of a refresh token: the running one, the one kept
// from a moment ago, or a new one.
func (m *Sessions) flight(ctx context.Context, token string) *flight {
	key := sha256.Sum256([]byte(token))
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for k, f := range m.flights {
		if !f.until.IsZero() && now.After(f.until) {
			delete(m.flights, k)
		}
	}
	if f, ok := m.flights[key]; ok {
		return f
	}
	f := &flight{done: make(chan struct{})}
	m.flights[key] = f
	// Not tied to the request that started it: others wait for it too.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
	go func() {
		defer cancel()
		f.tokens, f.err = m.refresh(ctx, token)
		keep := keepResult
		if f.err != nil && !errors.Is(f.err, errRefused) {
			keep = keepOutage
			m.log.WarnContext(ctx, "session refresh failed", "err", f.err)
		}
		m.mu.Lock()
		f.until = m.now().Add(keep)
		m.mu.Unlock()
		close(f.done)
	}()
	return f
}

// end marks a session signed out, so that requests still in flight with its
// cookies are refused and cannot write them back.
func (m *Sessions) end(sid string) {
	if sid == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for k, until := range m.ended {
		if now.After(until) {
			delete(m.ended, k)
		}
	}
	m.ended[sid] = now.Add(keepEnded)
}

// started forgets an earlier sign-out: signing in again can keep the Keycloak
// session if Keycloak was not reached at sign-out.
func (m *Sessions) started(sid string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.ended, sid)
}

func (m *Sessions) isEnded(sid string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	until, ok := m.ended[sid]
	return ok && m.now().Before(until)
}

type accessClaims struct {
	SID         string `json:"sid"`
	RealmAccess struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

// tokenClaims reads a token that came straight from Keycloak; upstreams verify
// the signature.
func tokenClaims(access string) (accessClaims, bool) {
	var c accessClaims
	parts := strings.Split(access, ".")
	if len(parts) != 3 {
		return c, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return accessClaims{}, false
	}
	return c, true
}

func sessionID(access string) string {
	c, _ := tokenClaims(access)
	return c.SID
}

// writeEnded and writeUnavailable are the two answers the gateway gives itself.
// A client signs the user out on the first only.
func writeEnded(w http.ResponseWriter) {
	http.Error(w, "session ended, sign in again", http.StatusUnauthorized)
}

func writeUnavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	http.Error(w, "sign-in service unavailable, try again", http.StatusServiceUnavailable)
}
