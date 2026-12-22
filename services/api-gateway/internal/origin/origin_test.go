package origin

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParse(t *testing.T) {
	ok := map[string]string{
		"http://localhost:5173":       "http://localhost:5173",
		"HTTPS://App.Example.com":     "https://app.example.com",
		"https://app.example.com/":    "https://app.example.com",
		"https://app.example.com:443": "https://app.example.com",
		"http://app.example.com:80":   "http://app.example.com",
		"http://[::1]:8090":           "http://[::1]:8090",
	}
	for in, want := range ok {
		if got, valid := Parse(in); !valid || got != want {
			t.Errorf("Parse(%q) = %q, %v; want %q", in, got, valid, want)
		}
	}
	for _, in := range []string{
		"", "null", "*", "app.example.com", "//app.example.com", "ftp://app.example.com",
		"https://app.example.com/path", "https://app.example.com?q", "https://app.example.com#f",
		"https://user@app.example.com", "https://app.example.com ", "https://app.example.com\\",
		"https://app.example.com:", "https://app.example.com:0", "https://app.example.com:70000",
		"https://app%2eexample.com", "https://",
	} {
		if got, valid := Parse(in); valid {
			t.Errorf("Parse(%q) = %q, want refused", in, got)
		}
	}
}

func TestAllowsRequest(t *testing.T) {
	list := NewList("https://app.example.com, http://localhost:5173,*")
	cases := []struct {
		name    string
		origin  []string
		referer string
		want    bool
	}{
		{"allowed", []string{"https://app.example.com"}, "", true},
		{"allowed with port", []string{"http://localhost:5173"}, "", true},
		{"foreign", []string{"https://evil.example"}, "", false},
		{"null", []string{"null"}, "https://app.example.com/x", false},
		{"empty", []string{""}, "https://app.example.com/x", false},
		{"missing", nil, "", false},
		{"two values", []string{"https://app.example.com", "https://evil.example"}, "", false},
		{"referer fallback", nil, "https://app.example.com/jobs?x=1", true},
		{"foreign referer", nil, "https://evil.example/https://app.example.com", false},
		{"origin wins over referer", []string{"https://evil.example"}, "https://app.example.com/", false},
		{"suffix look-alike", []string{"https://app.example.com.evil.example"}, "", false},
		{"prefix look-alike", []string{"https://evilapp.example.com"}, "", false},
		{"subdomain", []string{"https://a.app.example.com"}, "", false},
		{"different port", []string{"https://app.example.com:8443"}, "", false},
		{"different scheme", []string{"http://app.example.com"}, "", false},
		{"other localhost port", []string{"http://localhost:9999"}, "", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		for _, o := range c.origin {
			r.Header.Add("Origin", o)
		}
		if c.referer != "" {
			r.Header.Set("Referer", c.referer)
		}
		if got := list.AllowsRequest(r); got != c.want {
			t.Errorf("%s: allowed = %v, want %v", c.name, got, c.want)
		}
	}
}
