// Package keycloak is a thin Keycloak Admin REST client used to
// provision login identities during operator-driven onboarding. It is
// deliberately small — just enough to create a user, give them a realm
// role, and (for saga compensation) delete a user again.
//
// Auth model: the client authenticates to the **master** realm as the
// Keycloak admin via the built-in `admin-cli` public client (password
// grant) and then operates on the target realm's Admin API. That admin
// is a superuser, so no extra service-account wiring is needed for dev.
// For production, swap the password grant for a confidential client with
// a service account scoped to `manage-users` + `manage-realm`.
package keycloak

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ErrUserExists is returned when a username/email already maps to a
// Keycloak user — the caller can treat it as a soft conflict (409).
var ErrUserExists = errors.New("keycloak: user already exists")

type Config struct {
	BaseURL string // e.g. http://localhost:8080 (no trailing slash needed)
	Realm   string // target realm, e.g. "truckwork"

	// Master-realm admin (password grant) — the simple dev path. A
	// superuser, so prefer the scoped service account below for prod.
	AdminUser     string
	AdminPassword string

	// Scoped service account (recommended for prod): a confidential client
	// in the TARGET realm whose service account holds only `manage-users`.
	// When SAClientSecret is set, the client authenticates via the
	// client_credentials grant and the master-admin fields are ignored.
	SAClientID     string
	SAClientSecret string

	// HTTPClient is optional; a sane default with a timeout is used when nil.
	HTTPClient *http.Client
}

type Client struct {
	cfg  Config
	http *http.Client

	mu       sync.Mutex
	token    string
	tokenExp time.Time
}

func New(cfg Config) *Client {
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &Client{cfg: cfg, http: hc}
}

// ProvisionUserInput is the identity to create.
type ProvisionUserInput struct {
	Username     string
	Email        string
	FirstName    string
	LastName     string
	Role         string // realm role to assign (e.g. "driver"); skipped if ""
	TempPassword string // temporary password; user must reset on first login
}

// ProvisionUser creates an enabled Keycloak user with an inline temporary
// password and a forced UPDATE_PASSWORD action, then assigns the given
// realm role. It returns the new user's id — which is the `sub` callers
// must mirror into their own business row so server-side scoping lines up.
//
// If role assignment fails, the just-created user is deleted so a retry
// starts from a clean slate (saga compensation for the identity half).
func (c *Client) ProvisionUser(ctx context.Context, in ProvisionUserInput) (string, error) {
	body := map[string]any{
		"username":      in.Username,
		"email":         in.Email,
		"firstName":     in.FirstName,
		"lastName":      in.LastName,
		"enabled":       true,
		"emailVerified": false,
	}
	if in.TempPassword != "" {
		body["credentials"] = []map[string]any{{
			"type": "password", "value": in.TempPassword, "temporary": true,
		}}
		body["requiredActions"] = []string{"UPDATE_PASSWORD"}
	}

	res, err := c.do(ctx, http.MethodPost, "/admin/realms/"+c.cfg.Realm+"/users", body)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusConflict {
		return "", ErrUserExists
	}
	if res.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("keycloak: create user: %s", res.Status)
	}
	userID := userIDFromLocation(res.Header.Get("Location"))
	if userID == "" {
		return "", errors.New("keycloak: create user: no id in Location header")
	}

	if in.Role != "" {
		if err := c.assignRealmRole(ctx, userID, in.Role); err != nil {
			// Compensate: drop the orphaned identity so a retry is clean.
			_ = c.DeleteUser(ctx, userID)
			return "", err
		}
	}
	return userID, nil
}

// DeleteUser removes a Keycloak user. A 404 is treated as success so the
// call is idempotent (safe to use as compensation).
func (c *Client) DeleteUser(ctx context.Context, userID string) error {
	res, err := c.do(ctx, http.MethodDelete, "/admin/realms/"+c.cfg.Realm+"/users/"+userID, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil
	}
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("keycloak: delete user: %s", res.Status)
	}
	return nil
}

func (c *Client) assignRealmRole(ctx context.Context, userID, role string) error {
	// Fetch the role representation (id + name) the mapping endpoint needs.
	res, err := c.do(ctx, http.MethodGet, "/admin/realms/"+c.cfg.Realm+"/roles/"+url.PathEscape(role), nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("keycloak: lookup role %q: %s", role, res.Status)
	}
	var rr struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(res.Body).Decode(&rr); err != nil {
		return fmt.Errorf("keycloak: decode role %q: %w", role, err)
	}

	res2, err := c.do(ctx, http.MethodPost,
		"/admin/realms/"+c.cfg.Realm+"/users/"+userID+"/role-mappings/realm",
		[]map[string]any{{"id": rr.ID, "name": rr.Name}})
	if err != nil {
		return err
	}
	defer res2.Body.Close()
	if res2.StatusCode/100 != 2 {
		return fmt.Errorf("keycloak: assign role %q: %s", role, res2.Status)
	}
	return nil
}

// do issues an authenticated Admin-API request, refreshing the admin
// token once on a 401 in case it expired between calls.
func (c *Client) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	res, err := c.doOnce(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusUnauthorized {
		res.Body.Close()
		c.invalidateToken()
		return c.doOnce(ctx, method, path, body)
	}
	return res, nil
}

func (c *Client) doOnce(ctx context.Context, method, path string, body any) (*http.Response, error) {
	tok, err := c.adminToken(ctx)
	if err != nil {
		return nil, err
	}
	var rdr *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("keycloak: marshal body: %w", err)
		}
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(req)
}

func (c *Client) invalidateToken() {
	c.mu.Lock()
	c.token, c.tokenExp = "", time.Time{}
	c.mu.Unlock()
}

// adminToken returns a cached master-realm admin token, fetching a fresh
// one (password grant via admin-cli) when the cache is empty or expiring.
func (c *Client) adminToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.token != "" && time.Now().Before(c.tokenExp) {
		t := c.token
		c.mu.Unlock()
		return t, nil
	}
	c.mu.Unlock()

	// Prefer the scoped service account (client_credentials on the target
	// realm); fall back to the master-realm admin password grant for dev.
	var endpoint string
	var form url.Values
	if c.cfg.SAClientSecret != "" {
		endpoint = c.cfg.BaseURL + "/realms/" + c.cfg.Realm + "/protocol/openid-connect/token"
		form = url.Values{
			"grant_type":    {"client_credentials"},
			"client_id":     {c.cfg.SAClientID},
			"client_secret": {c.cfg.SAClientSecret},
		}
	} else {
		endpoint = c.cfg.BaseURL + "/realms/master/protocol/openid-connect/token"
		form = url.Values{
			"grant_type": {"password"},
			"client_id":  {"admin-cli"},
			"username":   {c.cfg.AdminUser},
			"password":   {c.cfg.AdminPassword},
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("keycloak: admin token: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("keycloak: admin token: %s", res.Status)
	}
	var tr struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(res.Body).Decode(&tr); err != nil {
		return "", fmt.Errorf("keycloak: decode token: %w", err)
	}
	if tr.AccessToken == "" {
		return "", errors.New("keycloak: empty access token")
	}

	c.mu.Lock()
	c.token = tr.AccessToken
	// Refresh 30s early so a token never expires mid-request.
	c.tokenExp = time.Now().Add(time.Duration(tr.ExpiresIn-30) * time.Second)
	c.mu.Unlock()
	return tr.AccessToken, nil
}

// TempPassword returns a URL-safe one-time secret for a freshly
// provisioned account. It is handed to the user once (via the invite)
// and must be reset on first login (the UPDATE_PASSWORD action). Never
// store or log the result.
func TempPassword() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("keycloak: generate temp password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// SplitName turns a free-text full name into (firstName, lastName) for
// Keycloak's user fields. A single-token name goes entirely in first.
func SplitName(name string) (first, last string) {
	parts := strings.Fields(name)
	switch len(parts) {
	case 0:
		return "", ""
	case 1:
		return parts[0], ""
	default:
		return parts[0], strings.Join(parts[1:], " ")
	}
}

// userIDFromLocation pulls the trailing path segment (the new user id)
// out of the Location header Keycloak returns on 201 Created.
func userIDFromLocation(loc string) string {
	if loc == "" {
		return ""
	}
	loc = strings.TrimRight(loc, "/")
	if i := strings.LastIndexByte(loc, '/'); i >= 0 {
		return loc[i+1:]
	}
	return ""
}
