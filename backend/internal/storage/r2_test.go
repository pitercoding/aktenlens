package storage_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/storage/storagetest"
)

// s3mockImage is a pinned release of Adobe's S3Mock, a small S3-compatible
// server made for tests. The version is fixed on purpose: tests must not change
// when "latest" does. (MinIO no longer publishes public images.)
const s3mockImage = "adobe/s3mock:4.11.0"

// TestR2 runs the shared contract against a real S3-compatible server in a
// throwaway container. Cloudflare R2 speaks the same S3 protocol.
func TestR2(t *testing.T) {
	ctx := context.Background()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        s3mockImage,
			ExposedPorts: []string{"9090/tcp"},
			WaitingFor:   wait.ForListeningPort("9090/tcp").WithStartupTimeout(2 * time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start S3Mock: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(container) })

	host, err := container.PortEndpoint(ctx, "9090/tcp", "")
	if err != nil {
		t.Fatalf("S3Mock address: %v", err)
	}

	// S3Mock accepts any credentials.
	const accessKey, secretKey = "test-key", "test-secret"

	// A plain client only to create buckets. The code under test is storage.R2.
	admin, err := minio.New(host, &minio.Options{
		Creds: credentials.NewStaticV4(accessKey, secretKey, ""),
	})
	if err != nil {
		t.Fatalf("admin client: %v", err)
	}

	// A new bucket per call: every test starts with an empty storage.
	newR2 := func(t *testing.T) *storage.R2 {
		t.Helper()

		bucket := "test-" + uuid.NewString()
		if err := admin.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
			t.Fatalf("create bucket: %v", err)
		}

		r2, err := storage.NewR2(storage.R2Config{
			Endpoint:        "http://" + host,
			Bucket:          bucket,
			AccessKeyID:     accessKey,
			SecretAccessKey: secretKey,
			Region:          "us-east-1", // R2 itself uses "auto"
		})
		if err != nil {
			t.Fatalf("new R2: %v", err)
		}

		return r2
	}

	storagetest.Run(t, func(t *testing.T) storage.Storage { return newR2(t) })

	// What this mock cannot prove: it ignores the expiry time and the
	// signature. Those two are checked once, against the real R2, by hand.
	t.Run("a presigned link downloads the file as a PDF attachment", func(t *testing.T) {
		r2 := newR2(t)
		key := storage.Key(uuid.New(), uuid.New())
		content := []byte("%PDF-1.4 presigned")
		if err := r2.Put(ctx, key, bytes.NewReader(content), int64(len(content))); err != nil {
			t.Fatalf("put: %v", err)
		}

		link, err := r2.PresignGet(ctx, key, `résumé "final".pdf`, 2*time.Minute)
		if err != nil {
			t.Fatalf("presign: %v", err)
		}

		// No credentials here: the link alone must work.
		resp, err := http.Get(link) //nolint:gosec,noctx // G107: a test server we started
		if err != nil {
			t.Fatalf("download: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if resp.StatusCode != http.StatusOK || !bytes.Equal(body, content) {
			t.Fatalf("expected 200 and the same bytes, got %d %q", resp.StatusCode, body)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "application/pdf" {
			t.Fatalf("expected application/pdf, got %q", ct)
		}
		disposition, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
		if err != nil || disposition != "attachment" || params["filename"] != `résumé "final".pdf` {
			t.Fatalf("expected an attachment with the original name, got %q (%v)", resp.Header.Get("Content-Disposition"), err)
		}
	})

	t.Run("the link lifetime is the one asked for", func(t *testing.T) {
		r2 := newR2(t)

		link, err := r2.PresignGet(ctx, storage.Key(uuid.New(), uuid.New()), "a.pdf", 2*time.Minute)
		if err != nil {
			t.Fatalf("presign: %v", err)
		}

		u, err := url.Parse(link)
		if err != nil {
			t.Fatalf("parse the link: %v", err)
		}
		if got := u.Query().Get("X-Amz-Expires"); got != "120" {
			t.Fatalf("expected X-Amz-Expires=120, got %q", got)
		}
	})

	t.Run("a bad lifetime or key is refused", func(t *testing.T) {
		r2 := newR2(t)
		key := storage.Key(uuid.New(), uuid.New())

		for name, ttl := range map[string]time.Duration{
			"zero":     0,
			"negative": -time.Minute,
			"too long": 8 * 24 * time.Hour,
		} {
			if _, err := r2.PresignGet(ctx, key, "a.pdf", ttl); err == nil {
				t.Fatalf("a %s lifetime must be refused", name)
			}
		}

		if _, err := r2.PresignGet(ctx, "../etc/passwd", "a.pdf", time.Minute); !errors.Is(err, storage.ErrInvalidKey) {
			t.Fatalf("expected ErrInvalidKey, got %v", err)
		}
	})
}

func TestNewR2RejectsBadConfig(t *testing.T) {
	good := storage.R2Config{
		Endpoint:        "https://abc123.eu.r2.cloudflarestorage.com",
		Bucket:          "aktenlens",
		AccessKeyID:     "key",
		SecretAccessKey: "secret",
	}

	cases := map[string]func(c *storage.R2Config){
		"no endpoint":               func(c *storage.R2Config) { c.Endpoint = "" },
		"endpoint without a scheme": func(c *storage.R2Config) { c.Endpoint = "abc123.r2.cloudflarestorage.com" },
		"endpoint with a path":      func(c *storage.R2Config) { c.Endpoint = "https://abc123.r2.cloudflarestorage.com/bucket" },
		"endpoint with ftp":         func(c *storage.R2Config) { c.Endpoint = "ftp://abc123.r2.cloudflarestorage.com" },
		"no bucket":                 func(c *storage.R2Config) { c.Bucket = "" },
		"no access key":             func(c *storage.R2Config) { c.AccessKeyID = "" },
		"no secret":                 func(c *storage.R2Config) { c.SecretAccessKey = "" },
	}

	if _, err := storage.NewR2(good); err != nil {
		t.Fatalf("the good config must work, got %v", err)
	}

	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := good
			mutate(&cfg)

			if _, err := storage.NewR2(cfg); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

// The secret must never appear in an error message, which may reach the logs.
func TestNewR2ErrorsDoNotLeakTheSecret(t *testing.T) {
	_, err := storage.NewR2(storage.R2Config{
		Endpoint: "ftp://host", Bucket: "b", AccessKeyID: "key", SecretAccessKey: "super-secret-value",
	})

	if err == nil {
		t.Fatal("expected an error")
	}
	if got := fmt.Sprint(err); strings.Contains(got, "super-secret-value") {
		t.Fatalf("the error leaks the secret: %q", got)
	}
}
