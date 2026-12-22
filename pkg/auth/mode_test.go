package auth

import "testing"

// Locks in the fail-closed contract: auth-off only boots with the explicit
// INSECURE_ALLOW_NO_AUTH opt-in; otherwise CheckMode must error so the
// service refuses to serve unauthenticated.
func TestCheckMode(t *testing.T) {
	t.Run("auth enabled always ok", func(t *testing.T) {
		t.Setenv("INSECURE_ALLOW_NO_AUTH", "")
		if err := CheckMode(true); err != nil {
			t.Fatalf("auth enabled should be fine, got %v", err)
		}
	})

	t.Run("auth off without opt-in is refused", func(t *testing.T) {
		t.Setenv("INSECURE_ALLOW_NO_AUTH", "")
		if err := CheckMode(false); err == nil {
			t.Fatal("auth off without INSECURE_ALLOW_NO_AUTH must error (fail closed)")
		}
	})

	t.Run("auth off with explicit opt-in is allowed", func(t *testing.T) {
		for _, v := range []string{"1", "true", "TRUE", "True", "yes"} {
			t.Setenv("INSECURE_ALLOW_NO_AUTH", v)
			if err := CheckMode(false); err != nil {
				t.Errorf("INSECURE_ALLOW_NO_AUTH=%q should allow auth-off, got %v", v, err)
			}
		}
	})

	t.Run("garbage opt-in value is refused", func(t *testing.T) {
		for _, v := range []string{"false", "0", "no", "maybe", " true"} {
			t.Setenv("INSECURE_ALLOW_NO_AUTH", v)
			if err := CheckMode(false); err == nil {
				t.Errorf("INSECURE_ALLOW_NO_AUTH=%q must not enable auth-off", v)
			}
		}
	})
}

func TestCheckDevLogin(t *testing.T) {
	for _, tc := range []struct {
		auth, dev bool
		optIn     string
		wantErr   bool
	}{
		{false, false, "", false},
		{false, true, "", false},
		{false, true, "true", false},
		{false, false, "true", false},
		{true, false, "", false},
		{true, false, "true", false},
		{true, true, "", true},
		{true, true, "false", true},
		{true, true, "0", true},
		{true, true, " true", true},
		{true, true, "true", false},
		{true, true, "1", false},
		{true, true, "yes", false},
	} {
		t.Setenv("INSECURE_ALLOW_DEV_LOGIN", tc.optIn)
		if err := CheckDevLogin(tc.auth, tc.dev); (err != nil) != tc.wantErr {
			t.Errorf("CheckDevLogin(%v, %v) with opt-in %q: err = %v, wantErr %v", tc.auth, tc.dev, tc.optIn, err, tc.wantErr)
		}
	}
}
