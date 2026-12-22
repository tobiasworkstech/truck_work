// Package origin parses web origins and matches them against an exact
// allow-list. CORS, the cross-site request check and the return URL
// check all use it, so they cannot disagree about what an origin is.
package origin

import (
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// FromURL returns the canonical origin ("scheme://host[:port]", lower
// case, default port removed) of an absolute http or https URL.
func FromURL(raw string) (string, bool) {
	_, o, ok := parse(raw)
	return o, ok
}

// Parse is FromURL for a value that must be a bare origin, such as an
// Origin header or an allow-list entry. A single trailing slash is
// tolerated; a path, query or fragment is not.
func Parse(raw string) (string, bool) {
	u, o, ok := parse(raw)
	if !ok || (u.Path != "" && u.Path != "/") || strings.ContainsAny(raw, "?#") {
		return "", false
	}
	return o, true
}

// Unclean reports characters that browsers and Go read differently:
// backslashes, control characters and white space.
func Unclean(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return r == '\\' || r == unicode.ReplacementChar || unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0
}

func parse(raw string) (*url.URL, string, bool) {
	if raw == "" || Unclean(raw) {
		return nil, "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil {
		return nil, "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, "", false
	}
	host, port := u.Hostname(), u.Port()
	if strings.HasPrefix(u.Host, "[") {
		if ip := net.ParseIP(host); ip == nil {
			return nil, "", false
		}
		host = "[" + strings.ToLower(host) + "]"
	} else {
		if !validHostname(host) || strings.Count(u.Host, ":") > 1 {
			return nil, "", false
		}
		host = strings.ToLower(host)
	}
	if port == "" && strings.HasSuffix(u.Host, ":") {
		return nil, "", false
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, "", false
		}
		if (scheme == "http" && n == 80) || (scheme == "https" && n == 443) {
			port = ""
		} else {
			port = strconv.Itoa(n)
		}
	}
	if port != "" {
		host += ":" + port
	}
	return u, scheme + "://" + host, true
}

// validHostname accepts ASCII names only. Internationalised names must
// be given in their punycode form.
func validHostname(h string) bool {
	if h == "" {
		return false
	}
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.', r == '_':
		default:
			return false
		}
	}
	return true
}

// List is a set of canonical origins.
type List map[string]struct{}

// NewList builds a list from a comma-separated value plus any extra
// entries. Entries that are not origins are ignored, "*" included.
func NewList(csv string, extra ...string) List {
	l := List{}
	for _, raw := range append(strings.Split(csv, ","), extra...) {
		if o, ok := Parse(strings.TrimSpace(raw)); ok {
			l[o] = struct{}{}
		}
	}
	return l
}

// Allows reports whether a bare origin is on the list.
func (l List) Allows(raw string) bool {
	o, ok := Parse(raw)
	if !ok {
		return false
	}
	_, found := l[o]
	return found
}

// AllowsRequest reports whether the page that sent r is on the list.
// It reads Origin, or the origin of Referer when Origin is absent. A
// request with neither, or with "Origin: null", is not allowed.
func (l List) AllowsRequest(r *http.Request) bool {
	if values, present := r.Header["Origin"]; present {
		return len(values) == 1 && l.Allows(values[0])
	}
	o, ok := FromURL(r.Header.Get("Referer"))
	return ok && l.Allows(o)
}

// SafeMethod reports whether a method must not change state.
func SafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}
