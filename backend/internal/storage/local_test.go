package storage_test

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/storage/storagetest"
)

// newLocalIn opens a Local storage in dir and closes it when the test ends.
func newLocalIn(t *testing.T, dir string) *storage.Local {
	t.Helper()

	l, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatalf("new local storage: %v", err)
	}
	// Registered after t.TempDir(), so it runs first: Windows cannot remove a
	// folder that is still open.
	t.Cleanup(func() { _ = l.Close() })

	return l
}

// The same contract as the memory storage: if both pass it, they behave alike.
func TestLocal(t *testing.T) {
	storagetest.Run(t, func(t *testing.T) storage.Storage {
		return newLocalIn(t, t.TempDir())
	})
}

func TestNewLocal(t *testing.T) {
	t.Run("creates the folder when it does not exist", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "a", "b", "uploads")

		newLocalIn(t, dir)

		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("expected the folder %s to exist, got %v", dir, err)
		}
	})

	t.Run("refuses an empty folder name", func(t *testing.T) {
		if _, err := storage.NewLocal(""); err == nil {
			t.Fatal("expected an error")
		}
	})
}

// The layout is documented because it helps debugging: one folder per tenant,
// one file per document.
func TestLocalLayout(t *testing.T) {
	dir := t.TempDir()
	l := newLocalIn(t, dir)

	err := l.Put(context.Background(), tenantID+"/"+docID, strings.NewReader("hello"), 5)
	if err != nil {
		t.Fatalf("put: %v", err)
	}

	// The path comes from a test folder and two constants, not from input.
	got, err := os.ReadFile(filepath.Join(dir, tenantID, docID)) //nolint:gosec // G304: see above
	if err != nil || string(got) != "hello" {
		t.Fatalf("expected the file <root>/<tenant>/<document>, got %q (err %v)", got, err)
	}
}

// Files are written under a temporary name and renamed at the end. Neither a
// success nor a failure may leave the temporary file behind.
func TestLocalLeavesNoTemporaryFiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	l := newLocalIn(t, dir)

	if err := l.Put(ctx, tenantID+"/"+docID, strings.NewReader("ok"), 2); err != nil {
		t.Fatalf("put: %v", err)
	}
	// A failure: the reader has fewer bytes than the size.
	if err := l.Put(ctx, tenantID+"/"+docID, strings.NewReader("short"), 1000); err == nil {
		t.Fatal("expected an error")
	}

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".upload-") {
			t.Errorf("temporary file left behind: %s", path)
		}

		return err
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
}

// os.Root keeps every operation inside the folder, even if someone plants a
// symbolic link there. These tests prove that a link cannot make us read or
// write outside of it.
func TestLocalDoesNotFollowLinksOutOfTheRoot(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	outside := t.TempDir()

	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top secret"), 0o600); err != nil {
		t.Fatalf("write the secret: %v", err)
	}

	l := newLocalIn(t, dir)
	key := tenantID + "/" + docID

	t.Run("a link to a file outside is not read", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(dir, tenantID), 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.Symlink(secret, filepath.Join(dir, tenantID, docID)); err != nil {
			t.Skipf("cannot create symbolic links here: %v", err)
		}

		rc, err := l.Open(ctx, key)
		if err == nil {
			content, _ := io.ReadAll(rc)
			_ = rc.Close()
			t.Fatalf("the link was followed and returned %q", content)
		}
	})

	t.Run("a link to a folder outside is not written through", func(t *testing.T) {
		otherTenant := "99999999-8888-7777-6666-555555555555"
		if err := os.Symlink(outside, filepath.Join(dir, otherTenant)); err != nil {
			t.Skipf("cannot create symbolic links here: %v", err)
		}

		err := l.Put(ctx, otherTenant+"/"+docID, strings.NewReader("data"), 4)

		if err == nil {
			t.Fatal("the link was followed: a file was written outside the root")
		}
		if _, statErr := os.Stat(filepath.Join(outside, docID)); statErr == nil {
			t.Fatal("a file appeared outside the root")
		}
	})
}
