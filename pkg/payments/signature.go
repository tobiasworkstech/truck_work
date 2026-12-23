package payments

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// SignatureHeader carries "t=<unix>,v1=<hex hmac-sha256(secret, t.body)>".
const SignatureHeader = "X-Bank-Signature"

// SignatureTolerance is how far t may be from now.
const SignatureTolerance = 5 * time.Minute

// ErrSignature covers every way a webhook signature can be wrong.
var ErrSignature = errors.New("invalid webhook signature")

func mac(secret, t string, body []byte) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(t + "."))
	h.Write(body)
	return h.Sum(nil)
}

// Sign returns the header value for body sent at time at.
func Sign(secret string, at time.Time, body []byte) string {
	t := strconv.FormatInt(at.Unix(), 10)
	return "t=" + t + ",v1=" + hex.EncodeToString(mac(secret, t, body))
}

// Verify checks header over the raw body, in constant time.
func Verify(secret, header string, body []byte, now time.Time) error {
	tPart, vPart, ok := strings.Cut(header, ",")
	if !ok || secret == "" {
		return ErrSignature
	}
	t, ok1 := strings.CutPrefix(tPart, "t=")
	v, ok2 := strings.CutPrefix(vPart, "v1=")
	if !ok1 || !ok2 {
		return ErrSignature
	}
	unix, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return ErrSignature
	}
	got, err := hex.DecodeString(v)
	if err != nil || !hmac.Equal(got, mac(secret, t, body)) {
		return ErrSignature
	}
	if d := now.Sub(time.Unix(unix, 0)); d > SignatureTolerance || d < -SignatureTolerance {
		return ErrSignature
	}
	return nil
}
