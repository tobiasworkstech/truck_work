package oidc

import (
	"net/url"
	"strings"
	"testing"

	"github.com/tobiasworkstech/truck_work/services/api-gateway/internal/origin"
)

var returnOrigins = origin.NewList(allowed)

var refusedReturnURLs = []string{
	"", "dashboard", "//evil.example", "///evil.example", `/\evil.example`, `\\evil.example`,
	"/%2F%2Fevil.example", "/%2Fevil.example", "/%5Cevil.example", "/%255Cevil.example",
	"/a%0d%0aSet-Cookie:x", "/%09/evil.example", "/ /evil.example", " /jobs", "/jobs\n",
	"/%E3%80%80", "/%zz",
	"https://evil.example/", "https://app.example.com.evil.example/", "https://evilapp.example.com/",
	"https://app.example.com:8443/", "http://app.example.com/", "http://localhost:9999/",
	"http://127.0.0.1:5173/", "https://app.example.com@evil.example/", "https://user@app.example.com/",
	`https://evil.example\@app.example.com/`, "https:evil.example", "https:/evil.example",
	"https:////evil.example", "javascript:alert(1)", "data:text/html,x", "ftp://app.example.com/",
}

func TestSafeReturnURL(t *testing.T) {
	accepted := map[string]string{
		"/":                                  "/",
		"/jobs/1?tab=a#b":                    "/jobs/1?tab=a#b",
		"https://app.example.com":            "https://app.example.com",
		"HTTPS://APP.EXAMPLE.COM:443/jobs":   "https://app.example.com/jobs",
		"http://localhost:5173/invoices?x=1": "http://localhost:5173/invoices?x=1",
		"https://app.example.com//evil":      "",
	}
	for in, want := range accepted {
		got, ok := safeReturnURL(in, returnOrigins)
		if ok != (want != "") || got != want {
			t.Errorf("safeReturnURL(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range refusedReturnURLs {
		if got, ok := safeReturnURL(in, returnOrigins); ok {
			t.Errorf("safeReturnURL(%q) accepted as %q", in, got)
		}
	}
}

// No accepted value may resolve, from the gateway, to an origin other
// than the gateway itself or one on the list.
func FuzzSafeReturnURL(f *testing.F) {
	for _, s := range refusedReturnURLs {
		f.Add(s)
	}
	f.Add("/jobs?a=%2F%2Fx")
	f.Add("https://app.example.com/a/../../b")
	base, err := url.Parse(redirectURL)
	if err != nil {
		f.Fatal(err)
	}
	trusted := TrustedOrigins(allowed, redirectURL)
	f.Fuzz(func(t *testing.T, in string) {
		got, ok := safeReturnURL(in, returnOrigins)
		if !ok {
			return
		}
		if origin.Unclean(got) || strings.HasPrefix(got, "//") {
			t.Fatalf("%q accepted as unclean %q", in, got)
		}
		ref, err := url.Parse(got)
		if err != nil {
			t.Fatalf("%q accepted as unparsable %q: %v", in, got, err)
		}
		if ref.Scheme == "" && (ref.Host != "" || !strings.HasPrefix(got, "/")) {
			t.Fatalf("%q accepted as %q, not a plain path", in, got)
		}
		to := base.ResolveReference(ref)
		if to.User != nil || !trusted.Allows(to.Scheme+"://"+to.Host) {
			t.Fatalf("%q accepted as %q, which resolves to %s", in, got, to)
		}
	})
}
