package imgsniff

import (
	"io"
	"strings"
	"testing"
)

func TestSniff(t *testing.T) {
	cases := []struct {
		name, body, ext string
		ok              bool
	}{
		{"jpeg", "\xff\xd8\xff\xe0rest", ".jpg", true},
		{"png", "\x89PNG\r\n\x1a\nrest", ".png", true},
		{"heic", "\x00\x00\x00\x18ftypheic0000", ".heic", true},
		{"html", "<!DOCTYPE html><script>", "", false},
		{"empty", "", "", false},
		{"long", "\xff\xd8\xff" + strings.Repeat("a", 2000), ".jpg", true},
	}
	for _, c := range cases {
		_, ext, whole, ok, err := Sniff(strings.NewReader(c.body))
		if err != nil || ok != c.ok || ext != c.ext {
			t.Errorf("%s: ext %q ok %v err %v; want %q %v", c.name, ext, ok, err, c.ext, c.ok)
			continue
		}
		if b, _ := io.ReadAll(whole); string(b) != c.body {
			t.Errorf("%s: reader lost bytes", c.name)
		}
	}
}
