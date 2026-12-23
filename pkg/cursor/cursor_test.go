package cursor

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestEncodeEmptyIsBlank(t *testing.T) {
	if got := Encode(Cursor{}); got != "" {
		t.Fatalf("Encode(zero) = %q, want empty string", got)
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	id := uuid.New()
	// Truncate to microseconds: RFC3339Nano preserves nanos, but using a
	// round value keeps the equality check robust across platforms.
	ts := time.Date(2026, 5, 28, 12, 34, 56, 0, time.UTC)
	c := FromRow(ts, id)

	enc := Encode(c)
	if enc == "" {
		t.Fatal("Encode of a non-empty cursor returned empty string")
	}

	got, err := Decode(enc)
	if err != nil {
		t.Fatalf("Decode(%q) returned error: %v", enc, err)
	}
	if !got.Time.Equal(c.Time) {
		t.Errorf("round-trip time = %v, want %v", got.Time, c.Time)
	}
	if got.ID != c.ID {
		t.Errorf("round-trip id = %v, want %v", got.ID, c.ID)
	}
}

func TestDecodeEmptyIsZeroCursor(t *testing.T) {
	c, err := Decode("")
	if err != nil {
		t.Fatalf("Decode(\"\") returned error: %v", err)
	}
	if !c.Empty() {
		t.Errorf("Decode(\"\") = %+v, want zero cursor", c)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	cases := map[string]string{
		"invalid base64":        "!!!not base64!!!",
		"valid base64 non-json": "Zm9vYmFy", // "foobar"
		"json with bad uuid":    "eyJ0IjoiMjAyNi0wNS0yOFQwMDowMDowMFoiLCJpIjoibm90LWEtdXVpZCJ9",
	}
	for name, tok := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(tok); err == nil {
				t.Errorf("Decode(%q) = nil error, want error", tok)
			}
		})
	}
}

func TestEmptyReportsZeroValue(t *testing.T) {
	if !(Cursor{}).Empty() {
		t.Error("zero Cursor.Empty() = false, want true")
	}
	if (Cursor{Time: time.Now(), ID: uuid.New()}).Empty() {
		t.Error("populated Cursor.Empty() = true, want false")
	}
}
