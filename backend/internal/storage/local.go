package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/google/uuid"
)

// Local keeps objects as files in a folder on disk. It is meant for
// development: production uses R2, because the disk of the hosting service
// disappears on every restart.
//
// Layout: <root>/<tenant id>/<document id>.
type Local struct {
	// root is an os.Root: every operation through it stays inside the folder,
	// even if a symbolic link points elsewhere. That is a second protection
	// after ValidateKey.
	root *os.Root
}

// NewLocal opens (and creates, if needed) the folder dir.
func NewLocal(dir string) (*Local, error) {
	if dir == "" {
		return nil, errors.New("storage: the folder name is empty")
	}

	// Only the owner can read or enter the folder.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("storage: create folder: %w", err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("storage: open folder: %w", err)
	}

	return &Local{root: root}, nil
}

// Close releases the folder.
func (l *Local) Close() error {
	return l.root.Close()
}

// Put writes to a temporary file in the same folder and renames it at the
// end. A rename is atomic, so a reader (or a crash) never sees a half-written
// file, and a failed Put leaves an existing object untouched.
func (l *Local) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	if size < 0 {
		return fmt.Errorf("storage: negative size %d", size)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	tenantDir, _, _ := strings.Cut(key, "/")
	if err := l.root.MkdirAll(tenantDir, 0o700); err != nil {
		return fmt.Errorf("storage: create tenant folder: %w", err)
	}

	// O_EXCL: fail instead of reusing a file that already exists.
	tmpName := tenantDir + "/.upload-" + uuid.NewString()

	tmp, err := l.root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("storage: create temporary file: %w", err)
	}

	// CopyN fails with io.EOF if r has fewer than size bytes.
	_, err = io.CopyN(tmp, r, size)
	if err == nil {
		err = tmp.Sync() // push the bytes to disk before the rename
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = l.root.Remove(tmpName)

		return fmt.Errorf("storage: write %d bytes: %w", size, err)
	}

	if err := l.root.Rename(tmpName, key); err != nil {
		_ = l.root.Remove(tmpName)

		return fmt.Errorf("storage: move into place: %w", err)
	}

	return nil
}

func (l *Local) Open(_ context.Context, key string) (io.ReadCloser, error) {
	if err := ValidateKey(key); err != nil {
		return nil, err
	}

	f, err := l.root.Open(key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("storage: open: %w", err)
	}

	return f, nil
}

func (l *Local) Delete(_ context.Context, key string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}

	// A missing file is fine: Delete must be safe to repeat.
	if err := l.root.Remove(key); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("storage: delete: %w", err)
	}

	return nil
}
