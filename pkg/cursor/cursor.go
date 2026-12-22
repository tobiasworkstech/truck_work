// Package cursor encodes the (timestamp, id) keyset cursor used by
// every paginated list endpoint. List queries today cap at 100–500
// rows with no continuation token; once the table grows past that
// cap, results silently truncate. Keyset pagination here is opaque
// to clients — the cursor is a base64-encoded JSON blob — so the
// internal sort field can change without breaking the contract.
//
// Why time + uuid: every list in the platform sorts by created_at /
// scheduled_at DESC. Timestamps are not unique; adding the row's
// uuid as a tiebreaker gives a strictly monotonic key that keyset
// pagination needs. The cursor encodes both.
package cursor

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Cursor is the opaque continuation token clients pass back as
// `?cursor=...`. Zero value (empty Time + zero UUID) is the "start
// of stream" cursor — Encode returns "" for it.
type Cursor struct {
	Time time.Time
	ID   uuid.UUID
}

// Empty reports whether c is the zero cursor (= start of the list).
func (c Cursor) Empty() bool {
	return c.Time.IsZero() && c.ID == uuid.Nil
}

type wire struct {
	T time.Time `json:"t"`
	I string    `json:"i"`
}

// Encode returns "" for the zero cursor, otherwise base64-url JSON.
// "" lets callers stamp the response with `next_cursor: null` (or
// omit it entirely) when there are no more pages.
func Encode(c Cursor) string {
	if c.Empty() {
		return ""
	}
	body, _ := json.Marshal(wire{T: c.Time, I: c.ID.String()})
	return base64.RawURLEncoding.EncodeToString(body)
}

// Decode parses a client-supplied cursor. Empty string maps to the
// zero cursor (start of stream). Garbage maps to an error so a typo'd
// client gets HTTP 400 instead of silently re-reading page one.
func Decode(s string) (Cursor, error) {
	if s == "" {
		return Cursor{}, nil
	}
	body, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Cursor{}, errors.New("cursor: invalid base64")
	}
	var w wire
	if err := json.Unmarshal(body, &w); err != nil {
		return Cursor{}, errors.New("cursor: invalid payload")
	}
	id, err := uuid.Parse(w.I)
	if err != nil {
		return Cursor{}, errors.New("cursor: invalid id")
	}
	return Cursor{Time: w.T, ID: id}, nil
}

// FromRow is a tiny helper for List handlers that already have the
// last row's sort timestamp + id; saves them constructing Cursor
// inline.
func FromRow(t time.Time, id uuid.UUID) Cursor {
	return Cursor{Time: t, ID: id}
}
