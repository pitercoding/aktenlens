// Package storagetest holds the contract tests that every storage.Storage
// implementation must pass. It is only for tests: production code never
// imports it.
package storagetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/storage"
)

// Run runs the contract against a storage. newStorage must return an empty
// storage each time it is called, so the subtests do not affect each other.
func Run(t *testing.T, newStorage func(t *testing.T) storage.Storage) {
	t.Helper()

	ctx := context.Background()

	newKey := func() string { return storage.Key(uuid.New(), uuid.New()) }

	put := func(t *testing.T, s storage.Storage, key string, data []byte) {
		t.Helper()

		if err := s.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
			t.Fatalf("put: %v", err)
		}
	}

	read := func(t *testing.T, s storage.Storage, key string) []byte {
		t.Helper()

		rc, err := s.Open(ctx, key)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer func() { _ = rc.Close() }()

		data, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read: %v", err)
		}

		return data
	}

	t.Run("an object can be read back", func(t *testing.T) {
		s := newStorage(t)
		key := newKey()

		put(t, s, key, []byte("%PDF-1.4 hello"))

		if got := read(t, s, key); string(got) != "%PDF-1.4 hello" {
			t.Fatalf("expected the same bytes, got %q", got)
		}
	})

	t.Run("a big object is kept intact", func(t *testing.T) {
		s := newStorage(t)
		key := newKey()

		// 3 MiB with a pattern, so a lost or shifted byte would be noticed.
		data := make([]byte, 3<<20)
		for i := range data {
			data[i] = byte(i % 251)
		}
		put(t, s, key, data)

		if got := read(t, s, key); !bytes.Equal(got, data) {
			t.Fatal("the big object came back different")
		}
	})

	t.Run("a second put on the same key replaces the content", func(t *testing.T) {
		s := newStorage(t)
		key := newKey()

		put(t, s, key, []byte("first version, longer"))
		put(t, s, key, []byte("second"))

		if got := read(t, s, key); string(got) != "second" {
			t.Fatalf("expected the second content only, got %q", got)
		}
	})

	t.Run("different keys do not affect each other", func(t *testing.T) {
		s := newStorage(t)
		keyA, keyB := newKey(), newKey()

		put(t, s, keyA, []byte("A"))
		put(t, s, keyB, []byte("B"))
		if err := s.Delete(ctx, keyA); err != nil {
			t.Fatalf("delete: %v", err)
		}

		if got := read(t, s, keyB); string(got) != "B" {
			t.Fatalf("expected B to survive, got %q", got)
		}
	})

	t.Run("opening a missing key gives ErrNotFound", func(t *testing.T) {
		s := newStorage(t)

		_, err := s.Open(ctx, newKey())

		if !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("delete removes the object", func(t *testing.T) {
		s := newStorage(t)
		key := newKey()
		put(t, s, key, []byte("data"))

		if err := s.Delete(ctx, key); err != nil {
			t.Fatalf("delete: %v", err)
		}

		if _, err := s.Open(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("expected ErrNotFound after delete, got %v", err)
		}
	})

	t.Run("deleting a missing key is not an error", func(t *testing.T) {
		s := newStorage(t)

		if err := s.Delete(ctx, newKey()); err != nil {
			t.Fatalf("a retry of a delete must be safe, got %v", err)
		}
	})

	t.Run("a reader shorter than the size fails and stores nothing", func(t *testing.T) {
		s := newStorage(t)
		key := newKey()

		err := s.Put(ctx, key, strings.NewReader("only 10 b"), 1000)

		if err == nil {
			t.Fatal("expected an error: the reader has fewer bytes than the size")
		}
		if _, err := s.Open(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("a failed put must leave nothing behind, got %v", err)
		}
	})

	t.Run("a failed put keeps the object that was already there", func(t *testing.T) {
		s := newStorage(t)
		key := newKey()
		put(t, s, key, []byte("good content"))

		err := s.Put(ctx, key, strings.NewReader("short"), 1000)

		if err == nil {
			t.Fatal("expected an error")
		}
		if got := read(t, s, key); string(got) != "good content" {
			t.Fatalf("the old content must be intact, got %q", got)
		}
	})

	t.Run("invalid keys are refused by every operation", func(t *testing.T) {
		s := newStorage(t)

		badKeys := []string{
			"",
			"../../etc/passwd",
			"a/b",
			uuid.NewString(),
			"AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE/" + uuid.NewString(), // upper case
			uuid.NewString() + "/" + uuid.NewString() + "/extra",
			uuid.NewString() + "/..",
			"/" + uuid.NewString() + "/" + uuid.NewString(),
			uuid.NewString() + "\\" + uuid.NewString(),
		}

		for _, key := range badKeys {
			if err := s.Put(ctx, key, strings.NewReader("x"), 1); !errors.Is(err, storage.ErrInvalidKey) {
				t.Errorf("Put(%q): expected ErrInvalidKey, got %v", key, err)
			}
			if _, err := s.Open(ctx, key); !errors.Is(err, storage.ErrInvalidKey) {
				t.Errorf("Open(%q): expected ErrInvalidKey, got %v", key, err)
			}
			if err := s.Delete(ctx, key); !errors.Is(err, storage.ErrInvalidKey) {
				t.Errorf("Delete(%q): expected ErrInvalidKey, got %v", key, err)
			}
		}
	})
}
