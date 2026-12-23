package keycloak

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeKC stands in for a Keycloak server, recording the calls the client
// makes and returning canned responses keyed by the scenario under test.
type fakeKC struct {
	mu           sync.Mutex
	tokenCalls   int
	tokenPath    string
	tokenGrant   string
	createBody   string
	roleAssigned bool
	deleted      string

	conflict    bool // make user-create return 409
	roleMissing bool // make role lookup return 404
}

func (f *fakeKC) server(t *testing.T) *httptest.Server {
	t.Helper()
	newUserID := "abc-123-sub"
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/protocol/openid-connect/token"):
			f.tokenCalls++
			f.tokenPath = r.URL.Path
			_ = r.ParseForm()
			f.tokenGrant = r.PostFormValue("grant_type")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"admin-tok","expires_in":300}`))

		case r.Method == http.MethodPost && r.URL.Path == "/admin/realms/truckwork/users":
			buf := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(buf)
			f.createBody = string(buf)
			if f.conflict {
				w.WriteHeader(http.StatusConflict)
				return
			}
			w.Header().Set("Location", r.Host+"/admin/realms/truckwork/users/"+newUserID)
			w.WriteHeader(http.StatusCreated)

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/realms/truckwork/roles/"):
			if f.roleMissing {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			role := strings.TrimPrefix(r.URL.Path, "/admin/realms/truckwork/roles/")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"role-id","name":"` + role + `"}`))

		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/role-mappings/realm"):
			f.roleAssigned = true
			w.WriteHeader(http.StatusNoContent)

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/admin/realms/truckwork/users/"):
			f.deleted = strings.TrimPrefix(r.URL.Path, "/admin/realms/truckwork/users/")
			w.WriteHeader(http.StatusNoContent)

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
}

func newClient(url string) *Client {
	return New(Config{BaseURL: url, Realm: "truckwork", AdminUser: "admin", AdminPassword: "admin"})
}

func TestProvisionUserHappyPath(t *testing.T) {
	f := &fakeKC{}
	srv := f.server(t)
	defer srv.Close()
	c := newClient(srv.URL)

	id, err := c.ProvisionUser(context.Background(), ProvisionUserInput{
		Username: "newdriver", Email: "d@x.com", FirstName: "New", LastName: "Driver",
		Role: "driver", TempPassword: "Temp123!",
	})
	if err != nil {
		t.Fatalf("ProvisionUser: %v", err)
	}
	if id != "abc-123-sub" {
		t.Errorf("returned id = %q, want abc-123-sub (parsed from Location)", id)
	}
	if !f.roleAssigned {
		t.Error("realm role was not assigned")
	}
	// Temp password + forced reset must be in the create payload.
	if !strings.Contains(f.createBody, "UPDATE_PASSWORD") || !strings.Contains(f.createBody, "Temp123!") {
		t.Errorf("create body missing temp credential / required action: %s", f.createBody)
	}
	if !strings.Contains(f.createBody, `"temporary":true`) {
		t.Errorf("credential should be temporary: %s", f.createBody)
	}
}

func TestProvisionUserConflict(t *testing.T) {
	f := &fakeKC{conflict: true}
	srv := f.server(t)
	defer srv.Close()
	c := newClient(srv.URL)

	_, err := c.ProvisionUser(context.Background(), ProvisionUserInput{Username: "dup", Role: "driver"})
	if err != ErrUserExists {
		t.Fatalf("err = %v, want ErrUserExists", err)
	}
}

// If role assignment fails, the just-created identity must be cleaned up
// so a retry isn't blocked by an orphan user (saga compensation).
func TestProvisionUserCompensatesOnRoleFailure(t *testing.T) {
	f := &fakeKC{roleMissing: true}
	srv := f.server(t)
	defer srv.Close()
	c := newClient(srv.URL)

	_, err := c.ProvisionUser(context.Background(), ProvisionUserInput{
		Username: "x", Role: "driver", TempPassword: "p",
	})
	if err == nil {
		t.Fatal("expected an error when the role is missing")
	}
	if f.deleted != "abc-123-sub" {
		t.Errorf("orphan user not deleted; deleted=%q want abc-123-sub", f.deleted)
	}
}

func TestAdminTokenIsCachedAcrossCalls(t *testing.T) {
	f := &fakeKC{}
	srv := f.server(t)
	defer srv.Close()
	c := newClient(srv.URL)

	for i := 0; i < 3; i++ {
		if _, err := c.ProvisionUser(context.Background(), ProvisionUserInput{Username: "u", Role: "driver"}); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if f.tokenCalls != 1 {
		t.Errorf("token fetched %d times, want 1 (cached)", f.tokenCalls)
	}
}

// Dev path: master-realm admin password grant.
func TestAdminTokenUsesPasswordGrantByDefault(t *testing.T) {
	f := &fakeKC{}
	srv := f.server(t)
	defer srv.Close()
	c := newClient(srv.URL)
	if _, err := c.ProvisionUser(context.Background(), ProvisionUserInput{Username: "u", Role: "driver"}); err != nil {
		t.Fatalf("provision: %v", err)
	}
	if f.tokenGrant != "password" || f.tokenPath != "/realms/master/protocol/openid-connect/token" {
		t.Errorf("default auth used grant=%q path=%q, want password on master realm", f.tokenGrant, f.tokenPath)
	}
}

// Prod path: scoped service account uses client_credentials on the target
// realm — never the master superuser.
func TestServiceAccountUsesClientCredentials(t *testing.T) {
	f := &fakeKC{}
	srv := f.server(t)
	defer srv.Close()
	c := New(Config{
		BaseURL: srv.URL, Realm: "truckwork",
		SAClientID: "dispatch-sa", SAClientSecret: "shh",
	})
	if _, err := c.ProvisionUser(context.Background(), ProvisionUserInput{Username: "u", Role: "driver"}); err != nil {
		t.Fatalf("provision: %v", err)
	}
	if f.tokenGrant != "client_credentials" {
		t.Errorf("grant = %q, want client_credentials", f.tokenGrant)
	}
	if f.tokenPath != "/realms/truckwork/protocol/openid-connect/token" {
		t.Errorf("token path = %q, want the truckwork realm (not master)", f.tokenPath)
	}
}

func TestUserIDFromLocation(t *testing.T) {
	cases := map[string]string{
		"http://kc/admin/realms/truckwork/users/9f8e":  "9f8e",
		"http://kc/admin/realms/truckwork/users/9f8e/": "9f8e",
		"":           "",
		"no-slashes": "",
	}
	for loc, want := range cases {
		if got := userIDFromLocation(loc); got != want {
			t.Errorf("userIDFromLocation(%q) = %q, want %q", loc, got, want)
		}
	}
}
