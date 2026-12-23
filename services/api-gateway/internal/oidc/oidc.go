// Package oidc implements the SPA-facing OAuth 2.0 Authorization Code
// + PKCE handshake. Drives Keycloak with `golang.org/x/oauth2`,
// stores the resulting access token in an HttpOnly cookie keyed by
// internal/session.Codec, and exposes a small `/oauth/*` surface:
//
//	GET /oauth/login?return_to=…    kick off the dance
//	GET /oauth/callback              exchange code → session cookie
//	POST /oauth/logout?return_to=…   clear cookie + redirect end_session
//	GET /oauth/me                    JSON snapshot of the session
//	GET /oauth/health                liveness for the SPA to ping
package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/services/api-gateway/internal/origin"
	gwsession "github.com/tobiasworkstech/truck_work/services/api-gateway/internal/session"
)

type Handler struct {
	Provider    *oidc.Provider
	OAuth2      *oauth2.Config
	Verifier    *oidc.IDTokenVerifier
	Session     *gwsession.Codec
	Log         *slog.Logger
	IssuerURL   string
	RedirectURL string
	// DefaultReturnTo is where login/logout land when the caller gives
	// no return_to. The gateway serves no app at "/", so this must point
	// at a real SPA (a bare "/" would 404). Set from POST_LOGIN_REDIRECT.
	DefaultReturnTo string
	// ReturnOrigins are the origins an absolute return_to may name.
	ReturnOrigins origin.List
	// TrustedOrigins may send the logout request: ReturnOrigins plus the
	// gateway's own origin.
	TrustedOrigins origin.List
	// Sessions renews and ends the cookie sessions.
	Sessions *Sessions
	// EndSessionURL is Keycloak's logout endpoint, from discovery.
	EndSessionURL string
}

// New wires the Keycloak discovery + OAuth2 config + ID-token
// verifier in one shot. Failure here is intentionally fatal in main —
// we don't want the gateway to half-boot with auth wired but
// non-functional.
func New(ctx context.Context, issuer, clientID, clientSecret, redirectURL, defaultReturnTo, allowedOrigins string, sessions *Sessions, log *slog.Logger) (*Handler, error) {
	if issuer == "" || clientID == "" {
		return nil, errors.New("oidc: OIDC_ISSUER and OIDC_CLIENT_ID are required")
	}
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc: discover: %w", err)
	}
	cfg := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Endpoint:     provider.Endpoint(),
		RedirectURL:  redirectURL,
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email", "roles"},
	}
	// Set, so a refused grant is one call and not a probe of both styles.
	cfg.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	var discovery struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if err := provider.Claims(&discovery); err != nil {
		return nil, fmt.Errorf("oidc: discovery document: %w", err)
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: clientID})
	if defaultReturnTo == "" {
		defaultReturnTo = "/"
	}
	h := &Handler{
		Sessions:        sessions,
		EndSessionURL:   discovery.EndSession,
		Provider:        provider,
		OAuth2:          cfg,
		Verifier:        verifier,
		Session:         sessions.codec,
		Log:             log,
		IssuerURL:       issuer,
		RedirectURL:     redirectURL,
		DefaultReturnTo: defaultReturnTo,
		ReturnOrigins:   origin.NewList(allowedOrigins),
		TrustedOrigins:  TrustedOrigins(allowedOrigins, redirectURL),
	}
	sessions.refresh = h.refreshTokens
	return h, nil
}

// TrustedOrigins is the set of origins that may send a state-changing
// request with the session cookie: the configured allow-list and the
// gateway's own origin, taken from the configured redirect URL and
// never from request headers.
func TrustedOrigins(allowedOrigins, redirectURL string) origin.List {
	own, _ := origin.FromURL(redirectURL)
	return origin.NewList(allowedOrigins, own)
}

// Register mounts the /oauth/* routes on `mux`.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /oauth/login", h.login)
	mux.HandleFunc("GET /oauth/callback", h.callback)
	mux.HandleFunc("POST /oauth/logout", h.logout)
	mux.HandleFunc("GET /oauth/me", h.me)
	mux.HandleFunc("GET /oauth/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	returnTo := h.returnURL(r.URL.Query().Get("return_to"))

	verifier := randURLSafe(32)
	state := randURLSafe(16)

	// SHA256 challenge per RFC 7636 §4.2.
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	if err := h.Session.WritePKCE(w, gwsession.PKCE{
		Verifier: verifier,
		State:    state,
		ReturnTo: returnTo,
	}, gwsession.IsSecure(r)); err != nil {
		h.Log.ErrorContext(r.Context(), "write pkce cookie", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	authURL := h.OAuth2.AuthCodeURL(state,
		oauth2.SetAuthURLParam("code_challenge", challenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
	)
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (h *Handler) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if errStr := q.Get("error"); errStr != "" {
		http.Error(w,
			fmt.Sprintf("authorization failed: %s — %s", errStr, q.Get("error_description")),
			http.StatusBadRequest)
		return
	}
	code := q.Get("code")
	state := q.Get("state")
	if code == "" || state == "" {
		http.Error(w, "missing code or state", http.StatusBadRequest)
		return
	}

	pkce, err := h.Session.ReadPKCE(r)
	if err != nil || pkce == nil {
		http.Error(w, "no PKCE state — start /oauth/login again", http.StatusBadRequest)
		return
	}
	gwsession.ClearPKCE(w, gwsession.IsSecure(r))
	if pkce.State != state {
		http.Error(w, "state mismatch", http.StatusBadRequest)
		return
	}

	tok, err := h.OAuth2.Exchange(r.Context(), code,
		oauth2.SetAuthURLParam("code_verifier", pkce.Verifier),
	)
	if err != nil {
		h.Log.ErrorContext(r.Context(), "oidc exchange", "err", err)
		http.Error(w, "token exchange failed", http.StatusBadGateway)
		return
	}

	// Verify the ID token cheaply — it confirms Keycloak issued the
	// token chain. We DON'T forward the ID token to upstreams; only
	// the access token gets promoted to a Bearer header.
	rawID, _ := tok.Extra("id_token").(string)
	var sub, name, email string
	var roles []string
	if rawID != "" {
		idt, err := h.Verifier.Verify(r.Context(), rawID)
		if err == nil {
			var claims auth.Claims
			if err := idt.Claims(&claims); err == nil {
				sub = claims.Subject
				name = claims.PreferredName
				email = claims.Email
				roles = claims.RealmAccess.Roles
			}
		}
	}
	// If the ID-token path didn't fill sub/name/roles, fall back to
	// parsing the access token payload — same Keycloak realm so the
	// shape matches.
	if sub == "" {
		if c, err := auth.ParseAccessToken(tok.AccessToken); err == nil {
			sub = c.Subject
			name = c.PreferredName
			email = c.Email
			roles = c.RealmAccess.Roles
		}
	}

	set := newTokenSet(tok, time.Now())
	session := gwsession.Session{
		AccessToken: set.access,
		Subject:     sub,
		Name:        name,
		Email:       email,
		Roles:       roles,
		ExpiresAt:   set.expires,
		IssuedAt:    time.Now(),
		SID:         sessionID(set.access),
	}
	secure := gwsession.IsSecure(r)
	var writeErr error
	if set.refresh != "" {
		h.Sessions.started(session.SID)
		writeErr = h.Session.WriteTokens(w, session,
			gwsession.Refresh{Token: set.refresh, SID: session.SID, ExpiresAt: set.refreshExpires}, secure)
	} else {
		writeErr = h.Session.WriteSession(w, session, secure)
	}
	if writeErr != nil {
		h.Log.ErrorContext(r.Context(), "write session cookie", "err", writeErr)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, h.returnURL(pkce.ReturnTo), http.StatusFound)
}

// logout changes state, so it is POST only and, unless the caller
// sends its own Authorization header, must come from a trusted origin.
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" && !h.TrustedOrigins.AllowsRequest(r) {
		http.Error(w, "cross-site request refused", http.StatusForbidden)
		return
	}
	// End the Keycloak session with the refresh token, so no copy of the
	// cookies can be renewed, whether or not the browser follows on.
	h.signOut(r)
	// Drop the local cookies even if Keycloak is unreachable: the user is
	// signed out of our world.
	gwsession.ClearSession(w, gwsession.IsSecure(r))

	if h.EndSessionURL == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// Keycloak end-session also wants a post-logout redirect.
	u, _ := url.Parse(h.EndSessionURL)
	qs := u.Query()
	qs.Set("client_id", h.OAuth2.ClientID)
	qs.Set("post_logout_redirect_uri", h.returnURL(r.URL.Query().Get("return_to")))
	u.RawQuery = qs.Encode()
	// 303 so the browser follows with a GET.
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

// signOut forgets the session here and ends it at Keycloak.
func (h *Handler) signOut(r *http.Request) {
	s, err := h.Session.ReadSession(r)
	if err != nil || s == nil {
		return
	}
	h.Sessions.end(s.SID)
	rt := h.Session.ReadRefresh(r, *s)
	if rt == nil || h.EndSessionURL == "" {
		return
	}
	form := url.Values{"client_id": {h.OAuth2.ClientID}, "refresh_token": {rt.Token}}
	if h.OAuth2.ClientSecret != "" {
		form.Set("client_secret", h.OAuth2.ClientSecret)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.EndSessionURL, strings.NewReader(form.Encode()))
	if err != nil {
		h.Log.WarnContext(r.Context(), "revoke session", "err", err)
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.Log.WarnContext(r.Context(), "revoke session", "err", err)
		return
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		h.Log.WarnContext(r.Context(), "revoke session refused", "status", resp.StatusCode)
	}
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	s, state := h.Sessions.Resolve(w, r)
	switch state {
	case stateNone:
		http.Error(w, "no session", http.StatusUnauthorized)
		return
	case stateEnded:
		writeEnded(w)
		return
	case stateUnavailable:
		writeUnavailable(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"sub":        s.Subject,
		"name":       s.Name,
		"email":      s.Email,
		"roles":      s.Roles,
		"expires_at": s.ExpiresAt,
	})
}

// SessionMiddleware promotes a tw_session cookie into an
// `Authorization: Bearer <access_token>` header so the same upstream
// handlers that already accept JWTs keep working — they have no idea
// the gateway is doing cookie auth. It renews an access token that is
// about to expire, and answers 401 itself once the session is over.
//
// Browsers attach the cookie on their own, so a request that relies on
// it and may change state must come from a trusted origin, or it is
// refused before it reaches an upstream.
//
// If a Bearer header is already present the cookie is ignored —
// curl / mobile / dev-login keep working alongside the cookie flow.
func SessionMiddleware(sessions *Sessions, trusted origin.List, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				// Checked first: a refused request must not renew anything.
				if s, err := sessions.codec.ReadSession(r); err == nil && s != nil &&
					!origin.SafeMethod(r.Method) && !trusted.AllowsRequest(r) {
					log.WarnContext(r.Context(), "cross-site request refused", "method", r.Method, "path", r.URL.Path)
					http.Error(w, "cross-site request refused", http.StatusForbidden)
					return
				}
				s, state := sessions.Resolve(w, r)
				switch state {
				case stateEnded:
					writeEnded(w)
					return
				case stateUnavailable:
					writeUnavailable(w)
					return
				case stateActive:
					r.Header.Set("Authorization", "Bearer "+s.AccessToken)
				}
			}
			gwsession.StripCookies(r)
			next.ServeHTTP(w, r)
		})
	}
}

// randURLSafe returns a `n`-byte cryptographically random
// URL-safe base64 string.
func randURLSafe(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
