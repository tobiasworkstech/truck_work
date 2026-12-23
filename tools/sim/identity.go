// The extra customers. They are onboarded through the staff API and sign in to
// the sim stack's Keycloak with the temporary password they are given, the way
// a new user does: the sign-in form, then a password of their own. Passwords
// and tokens stay in memory and are never logged or reported.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const oidcClient = "truckwork-api"

var extraCustomerNames = []string{"Dana Demo", "Eli Example"}

var formAction = regexp.MustCompile(`action="([^"]+)"`)

// session keeps one user's tokens fresh.
type session struct {
	base string // Keycloak, on this machine
	http *http.Client

	mu      sync.Mutex
	access  string
	refresh string
	expires time.Time
}

func (s *session) token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Until(s.expires) > 30*time.Second {
		return s.access, nil
	}
	if err := s.grant(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.refresh}}); err != nil {
		return "", err
	}
	return s.access, nil
}

func (s *session) grant(ctx context.Context, form url.Values) error {
	form.Set("client_id", oidcClient)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		s.base+"/realms/truckwork/protocol/openid-connect/token", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.http.Do(req)
	if err != nil {
		return errors.New("token endpoint unreachable")
	}
	defer res.Body.Close()
	var out struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int    `json:"expires_in"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out) != nil || out.Access == "" {
		return fmt.Errorf("token endpoint answered %d", res.StatusCode)
	}
	s.access, s.refresh, s.expires = out.Access, out.Refresh, time.Now().Add(time.Duration(out.Expires)*time.Second)
	return nil
}

func randomString() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// signIn walks Keycloak's sign-in pages with a temporary password, chooses a
// new one, and exchanges the code (PKCE). Keycloak names itself keycloak:8080
// in its pages, so every address is moved to base.
func signIn(ctx context.Context, base, redirect, username, tempPassword string) (*session, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{
		Timeout: 10 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	base = strings.TrimRight(base, "/")
	verifier := randomString() + randomString()
	sum := sha256.Sum256([]byte(verifier))
	next := base + "/realms/truckwork/protocol/openid-connect/auth?" + url.Values{
		"client_id": {oidcClient}, "response_type": {"code"}, "scope": {"openid"}, "redirect_uri": {redirect},
		"state": {randomString()}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
	}.Encode()

	here, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	cookies := map[string]string{}
	password := randomString()
	var body url.Values // nil for a GET
	sentLogin := false
	for range 10 {
		method, reader := http.MethodGet, io.Reader(nil)
		if body != nil {
			method, reader = http.MethodPost, strings.NewReader(body.Encode())
		}
		req, err := http.NewRequestWithContext(ctx, method, next, reader)
		if err != nil {
			return nil, errors.New("bad sign-in address")
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for name, value := range cookies {
			req.AddCookie(&http.Cookie{Name: name, Value: value})
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, errors.New("sign-in page unreachable")
		}
		page, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		for _, c := range res.Cookies() {
			cookies[c.Name] = c.Value
		}
		body = nil

		if loc := res.Header.Get("Location"); res.StatusCode/100 == 3 && loc != "" {
			u, err := url.Parse(loc)
			if err != nil {
				return nil, errors.New("bad redirect")
			}
			if strings.HasPrefix(loc, redirect) {
				code := u.Query().Get("code")
				if code == "" {
					return nil, errors.New("sign-in refused")
				}
				s := &session{base: base, http: client}
				return s, s.grant(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code},
					"redirect_uri": {redirect}, "code_verifier": {verifier}})
			}
			u.Scheme, u.Host = here.Scheme, here.Host
			next = u.String()
			continue
		}
		m := formAction.FindSubmatch(page)
		if res.StatusCode != http.StatusOK || m == nil {
			return nil, fmt.Errorf("sign-in page answered %d without a form", res.StatusCode)
		}
		u, err := url.Parse(html.UnescapeString(string(m[1])))
		if err != nil {
			return nil, errors.New("bad form address")
		}
		u.Scheme, u.Host = here.Scheme, here.Host
		next = u.String()
		switch {
		case strings.Contains(string(page), `name="password-new"`):
			body = url.Values{"password-new": {password}, "password-confirm": {password}}
		case strings.Contains(string(page), `name="password"`):
			if sentLogin {
				return nil, errors.New("temporary password refused")
			}
			sentLogin = true
			body = url.Values{"username": {username}, "password": {tempPassword}}
		default:
			return nil, errors.New("sign-in asks for something the simulator does not know")
		}
	}
	return nil, errors.New("sign-in did not finish")
}

// onboardCustomers adds the extra customers. Whatever stands in the way, the
// run goes on with Carol alone and the report says why.
func (s *Sim) onboardCustomers(ctx context.Context) {
	alone := func(why string) { s.rec.Note("extra customers: " + why + "; the run used Carol alone") }
	switch {
	case !s.authOn:
		alone("auth is off, so there is nobody to sign in")
		return
	case s.cfg.Keycloak == "":
		alone("no -keycloak")
		return
	}
	probe := &session{base: strings.TrimRight(s.cfg.Keycloak, "/"), http: s.client.http}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probe.base+"/realms/truckwork/.well-known/openid-configuration", nil)
	if err != nil {
		alone("bad -keycloak")
		return
	}
	res, err := probe.http.Do(req)
	if err == nil {
		res.Body.Close()
	}
	if err != nil || res.StatusCode != http.StatusOK {
		alone("Keycloak is not reachable")
		return
	}
	admin := API{s.client, tokenAdmin}
	for _, name := range extraCustomerNames {
		var out struct {
			Customer Person `json:"customer"`
			Invite   *struct {
				Username     string `json:"username"`
				TempPassword string `json:"temp_password"`
			} `json:"invite"`
		}
		first, _, _ := strings.Cut(strings.ToLower(name), " ")
		if _, err := admin.post(ctx, "dispatch/customers/onboard", "dispatch/customers/onboard", map[string]string{
			"name": name, "email": "sim-" + s.runID + "-" + first + "@sim.invalid",
		}, &out, false); err != nil {
			alone("onboarding failed (" + err.Error() + ")")
			return
		}
		if out.Invite == nil {
			alone("onboarding made no login (dispatch-svc has no KEYCLOAK_ADMIN_URL)")
			return
		}
		sess, err := signIn(ctx, s.cfg.Keycloak, s.cfg.Redirect, out.Invite.Username, out.Invite.TempPassword)
		if err != nil {
			alone("sign-in failed: " + err.Error())
			return
		}
		key := "session:" + first
		s.client.sessions[key] = sess.token
		s.customers = append(s.customers, customerIdentity{Name: first, ID: out.Customer.ID, Token: key})
		s.rec.Did("extra_customer")
		s.log("sim", "onboarded", out.Customer.ID, first)
	}
}
