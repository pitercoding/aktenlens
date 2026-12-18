package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// R2Config says how to reach an S3-compatible bucket: Cloudflare R2 in
// production, a test server in tests.
type R2Config struct {
	// Endpoint is "https://<account>.eu.r2.cloudflarestorage.com": a scheme and
	// a host, nothing else.
	Endpoint        string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string // a secret: never log it, never put it in an error

	// Region is "auto" for R2 (the default when empty). Tests against another
	// server use that server's own region.
	Region string
}

// R2 keeps files in an S3-compatible bucket, with the minio-go client.
type R2 struct {
	client *minio.Client
	bucket string
}

// NewR2 checks the settings and builds the client. It does not call the
// network: a wrong key shows up on the first Put, as an error.
func NewR2(cfg R2Config) (*R2, error) {
	endpoint, secure, err := parseEndpoint(cfg.Endpoint)
	if err != nil {
		return nil, err
	}

	switch {
	case cfg.Bucket == "":
		return nil, errors.New("storage: the bucket name is required")
	case cfg.AccessKeyID == "":
		return nil, errors.New("storage: the access key id is required")
	case cfg.SecretAccessKey == "":
		return nil, errors.New("storage: the secret access key is required")
	}

	region := cfg.Region
	if region == "" {
		region = "auto"
	}

	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		Secure: secure,
		Region: region,
	})
	if err != nil {
		// minio-go does not put the keys in this error.
		return nil, fmt.Errorf("storage: create the S3 client: %w", err)
	}

	return &R2{client: client, bucket: cfg.Bucket}, nil
}

// parseEndpoint turns "https://host" into the host and whether to use TLS.
func parseEndpoint(raw string) (host string, secure bool, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", false, errors.New("storage: the endpoint must look like https://<account>.r2.cloudflarestorage.com")
	}

	switch u.Scheme {
	case "https":
		secure = true
	case "http":
		// Only for a local test server.
	default:
		return "", false, errors.New("storage: the endpoint must start with https:// (or http:// for a local test server)")
	}

	if u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.User != nil {
		return "", false, errors.New("storage: the endpoint must be only a scheme and a host, without a path")
	}

	return u.Host, secure, nil
}

// Put stores exactly size bytes under key. The content type is always PDF: it
// is the only type the API accepts.
func (r *R2) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	if err := ValidateKey(key); err != nil {
		return err
	}

	_, err := r.client.PutObject(ctx, r.bucket, key, body, size, minio.PutObjectOptions{
		ContentType: "application/pdf",
	})
	if err != nil {
		return fmt.Errorf("storage: put: %w", err)
	}

	return nil
}

// Open returns the content of key, or ErrNotFound.
func (r *R2) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ValidateKey(key); err != nil {
		return nil, err
	}

	obj, err := r.client.GetObject(ctx, r.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("storage: open: %w", err)
	}

	// GetObject is lazy: it only talks to the server on the first read. Stat
	// forces that now, so "not found" is reported here and not in the middle of
	// a download.
	if _, err := obj.Stat(); err != nil {
		_ = obj.Close()

		if isNoSuchKey(err) {
			return nil, ErrNotFound
		}

		return nil, fmt.Errorf("storage: open: %w", err)
	}

	return obj, nil
}

// Delete removes key. A key that does not exist is not an error: S3 answers
// success for it.
func (r *R2) Delete(ctx context.Context, key string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}

	if err := r.client.RemoveObject(ctx, r.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("storage: delete: %w", err)
	}

	return nil
}

// maxPresignTTL is the longest an S3 signed link can live (7 days).
const maxPresignTTL = 7 * 24 * time.Hour

// PresignGet returns a signed link to download key for ttl. The file name is
// only a suggestion for the browser: it is not part of the key.
func (r *R2) PresignGet(ctx context.Context, key, filename string, ttl time.Duration) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	if ttl <= 0 || ttl > maxPresignTTL {
		return "", errors.New("storage: the link lifetime must be between 0 and 7 days")
	}

	// These two answer headers are part of the signature, so the client cannot
	// change them. "attachment" makes the browser download the file instead of
	// opening it on the storage domain.
	params := url.Values{}
	params.Set("response-content-type", "application/pdf")
	params.Set("response-content-disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))

	link, err := r.client.PresignedGetObject(ctx, r.bucket, key, ttl, params)
	if err != nil {
		return "", fmt.Errorf("storage: presign: %w", err)
	}

	return link.String(), nil
}

func isNoSuchKey(err error) bool {
	return minio.ToErrorResponse(err).Code == "NoSuchKey"
}
