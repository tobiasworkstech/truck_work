package oidc

import (
	"net/url"
	"strings"

	"github.com/tobiasworkstech/truck_work/services/api-gateway/internal/origin"
)

// returnURL is the address to send the browser to after login or
// logout: the requested one if it is acceptable, else the default.
func (h *Handler) returnURL(requested string) string {
	if u, ok := safeReturnURL(requested, h.ReturnOrigins); ok {
		return u
	}
	return h.DefaultReturnTo
}

// safeReturnURL validates a caller-supplied return address and returns
// its normalised form. Two shapes are accepted: a path on the gateway
// that starts with exactly one slash, and an absolute http or https URL
// whose origin is on the allow-list.
func safeReturnURL(raw string, allowed origin.List) (string, bool) {
	if raw == "" || origin.Unclean(raw) {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return "", false
	}
	if strings.HasPrefix(raw, "/") {
		if strings.HasPrefix(raw, "//") || u.Scheme != "" || u.Host != "" || !safePath(u.EscapedPath()) {
			return "", false
		}
		return suffix(u), true
	}
	o, ok := origin.FromURL(raw)
	if !ok || !allowed.Allows(o) || (u.Path != "" && !safePath(u.EscapedPath())) {
		return "", false
	}
	return o + suffix(u), true
}

// safePath decodes a path until it stops changing and refuses it if any
// form starts with two slashes or holds a backslash, control character
// or white space.
func safePath(p string) bool {
	for range 5 {
		if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || origin.Unclean(p) {
			return false
		}
		decoded, err := url.PathUnescape(p)
		if err != nil {
			// Later forms cannot be checked, so refuse.
			return false
		}
		if decoded == p {
			return true
		}
		p = decoded
	}
	return false
}

// suffix is the path, query and fragment of u, re-encoded.
func suffix(u *url.URL) string {
	s := u.EscapedPath()
	if u.RawQuery != "" || u.ForceQuery {
		s += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		s += "#" + u.EscapedFragment()
	}
	return s
}
