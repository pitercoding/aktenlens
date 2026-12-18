// Package storage keeps the bytes of uploaded files. It knows nothing about
// documents, tenants or users: it only stores and returns bytes under a key.
//
// Implementations: Memory (tests), Local (a folder on disk, development) and,
// later, R2 (Cloudflare, production). They all pass the same contract tests in
// package storagetest.
package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

var (
	// ErrNotFound means there is no object under that key.
	ErrNotFound = errors.New("storage: object not found")

	// ErrInvalidKey means the key is not "<uuid>/<uuid>". See ValidateKey.
	ErrInvalidKey = errors.New("storage: invalid key")
)

// Storage stores files by key. Every method refuses an invalid key with
// ErrInvalidKey before doing anything else.
type Storage interface {
	// Put stores exactly size bytes read from r under key. If key already
	// exists, its content is replaced. If r has fewer than size bytes, Put
	// fails and leaves nothing new behind (an existing object stays as it was).
	Put(ctx context.Context, key string, r io.Reader, size int64) error

	// Open returns the content of key, or ErrNotFound. The caller must close it.
	Open(ctx context.Context, key string) (io.ReadCloser, error)

	// Delete removes key. Deleting a key that does not exist is not an error,
	// so a retry after a failure is always safe.
	Delete(ctx context.Context, key string) error
}

// Presigner is implemented by storages that can give out a temporary link to
// download an object straight from the storage (R2). The link works without
// our credentials, so it must be short-lived. Memory and Local do not
// implement it.
type Presigner interface {
	// PresignGet returns a link that downloads key until ttl has passed. The
	// download is offered as an attachment named filename. The link is signed:
	// changing any part of it makes it stop working.
	PresignGet(ctx context.Context, key, filename string, ttl time.Duration) (string, error)
}
