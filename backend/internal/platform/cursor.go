package platform

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrInvalidCursor means the cursor sent by the client is not one we made.
var ErrInvalidCursor = errors.New("platform: invalid cursor")

// MaxCursorLength stops absurdly long cursors before they are decoded. Our own
// cursors are around 100 characters.
const MaxCursorLength = 512

// Cursor is a position in a list: the (created_at, id) of the last item of a
// page. The next page starts right after it ("keyset" pagination: no OFFSET,
// so the cost does not grow with the page number).
//
// A cursor is not secret and not signed. A forged one can only move the start
// of the list: the query still filters by the caller's tenant.
type Cursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// cursorJSON is the shape inside the encoded cursor.
type cursorJSON struct {
	CreatedAt time.Time `json:"t"`
	ID        uuid.UUID `json:"id"`
}

// String encodes the cursor as an opaque text for the client (base64 of JSON).
func (c Cursor) String() string {
	// Encoding a time and a UUID cannot fail.
	raw, _ := json.Marshal(cursorJSON{CreatedAt: c.CreatedAt.UTC(), ID: c.ID})

	return base64.RawURLEncoding.EncodeToString(raw)
}

// ParseCursor decodes a cursor and checks it. Anything unexpected is
// ErrInvalidCursor.
func ParseCursor(value string) (Cursor, error) {
	if len(value) > MaxCursorLength {
		return Cursor{}, ErrInvalidCursor
	}

	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return Cursor{}, ErrInvalidCursor
	}

	var parsed cursorJSON

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&parsed); err != nil || dec.More() {
		return Cursor{}, ErrInvalidCursor
	}
	if parsed.CreatedAt.IsZero() || parsed.ID == uuid.Nil {
		return Cursor{}, ErrInvalidCursor
	}

	return Cursor(parsed), nil
}
