// Package imgsniff decides whether an upload is an image from its bytes. The
// client's Content-Type and file name are never trusted.
package imgsniff

import (
	"bytes"
	"io"
	"net/http"
)

// Sniff reads the head of r. It returns the image's type, the extension to
// store it under and a reader that still yields the whole file. ok is false for
// anything but JPEG, PNG, WebP, GIF or HEIC/HEIF, the formats phones produce.
func Sniff(r io.Reader) (mime, ext string, whole io.Reader, ok bool, err error) {
	peek := make([]byte, 512)
	n, err := io.ReadFull(r, peek)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", "", nil, false, err
	}
	peek = peek[:n]
	mime, ok = Detect(peek)
	return mime, Ext(mime), io.MultiReader(bytes.NewReader(peek), r), ok, nil
}

// Detect runs http.DetectContentType on the leading bytes and adds the HEIC
// check the standard library lacks.
func Detect(peek []byte) (string, bool) {
	switch t := http.DetectContentType(peek); t {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return t, true
	}
	if heic(peek) {
		return "image/heic", true
	}
	return "", false
}

// heic recognises the ISO BMFF "ftyp" box with a HEIC brand.
func heic(peek []byte) bool {
	if len(peek) < 12 || string(peek[4:8]) != "ftyp" {
		return false
	}
	switch string(peek[8:12]) {
	case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
		return true
	}
	return false
}

// Ext is the file name suffix for a detected type.
func Ext(mime string) string {
	switch mime {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/heic", "image/heif":
		return ".heic"
	}
	return ""
}
