package document_test

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/document"
)

func TestCursorRoundTrip(t *testing.T) {
	// Postgres keeps microseconds, so the cursor must not lose them.
	want := document.Cursor{
		CreatedAt: time.Date(2026, 12, 17, 10, 30, 15, 123456000, time.UTC),
		ID:        uuid.New(),
	}

	got, err := document.ParseCursor(want.String())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) || got.ID != want.ID {
		t.Fatalf("expected %+v, got %+v", want, got)
	}
}

// A cursor comes from the client, so it is untrusted input.
func TestParseCursorRejectsGarbage(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	id := uuid.NewString()

	cases := map[string]string{
		"empty":                 "",
		"not base64":            "***not base64***",
		"not json":              enc("not json"),
		"empty object":          enc("{}"),
		"bad id":                enc(`{"t":"2026-12-17T10:00:00Z","id":"nope"}`),
		"zero id":               enc(`{"t":"2026-12-17T10:00:00Z","id":"00000000-0000-0000-0000-000000000000"}`),
		"bad date":              enc(`{"t":"yesterday","id":"` + id + `"}`),
		"unknown field":         enc(`{"t":"2026-12-17T10:00:00Z","id":"` + id + `","x":1}`),
		"data after the cursor": enc(`{"t":"2026-12-17T10:00:00Z","id":"` + id + `"} junk`),
	}

	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := document.ParseCursor(value)

			if err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}
