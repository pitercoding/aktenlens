package storage

import (
	"errors"
	"fmt"
	"strings"
)

// Config says which storage to use and how to reach it. It is shared by the API
// and the worker, so both read the same settings in the same way.
type Config struct {
	// Driver says where files live: "" (documents disabled), "local" (a folder
	// on disk, development) or "r2" (Cloudflare R2).
	Driver string

	// Dir is the folder used by the "local" driver.
	Dir string

	// The "r2" driver settings. R2SecretAccessKey is a secret: it must never be
	// printed or put in an error message.
	R2Endpoint        string
	R2Bucket          string
	R2AccessKeyID     string
	R2SecretAccessKey string
}

// LoadConfig reads and validates the storage settings. getenv is os.Getenv in
// production and a fake in tests. A wrong value is an error, so the program
// refuses to start instead of running with a setting nobody intended.
func LoadConfig(getenv func(string) string) (Config, error) {
	var (
		cfg Config
		err error
	)

	if cfg.Driver, err = parseDriver(getenv("STORAGE_DRIVER")); err != nil {
		return Config{}, fmt.Errorf("STORAGE_DRIVER: %w", err)
	}

	cfg.Dir = strings.TrimSpace(getenv("STORAGE_DIR"))
	if cfg.Driver == "local" && cfg.Dir == "" {
		return Config{}, errors.New("STORAGE_DIR: is required when STORAGE_DRIVER=local")
	}

	cfg.R2Endpoint = strings.TrimSpace(getenv("R2_ENDPOINT"))
	cfg.R2Bucket = strings.TrimSpace(getenv("R2_BUCKET"))
	cfg.R2AccessKeyID = strings.TrimSpace(getenv("R2_ACCESS_KEY_ID"))
	cfg.R2SecretAccessKey = strings.TrimSpace(getenv("R2_SECRET_ACCESS_KEY"))

	if cfg.Driver == "r2" {
		// Only the variable names go in the messages, never the values.
		required := []struct{ name, value string }{
			{"R2_ENDPOINT", cfg.R2Endpoint},
			{"R2_BUCKET", cfg.R2Bucket},
			{"R2_ACCESS_KEY_ID", cfg.R2AccessKeyID},
			{"R2_SECRET_ACCESS_KEY", cfg.R2SecretAccessKey},
		}
		for _, r := range required {
			if r.value == "" {
				return Config{}, fmt.Errorf("%s: is required when STORAGE_DRIVER=r2", r.name)
			}
		}
	}

	return cfg, nil
}

// parseDriver accepts "" (documents disabled), "local" or "r2", any case.
// Anything else is an error: a typo must not silently turn the feature off.
func parseDriver(value string) (string, error) {
	driver := strings.ToLower(strings.TrimSpace(value))

	switch driver {
	case "", "local", "r2":
		return driver, nil
	default:
		return "", fmt.Errorf("unknown driver %q (use \"local\" or \"r2\", or leave empty to disable documents)", value)
	}
}

// Open builds the storage chosen by the settings. It returns the storage (nil
// when documents are disabled) and a function that releases it; the function is
// always safe to call.
func Open(cfg Config) (Storage, func(), error) {
	switch cfg.Driver {
	case "":
		// Return a plain nil, not a nil *Local inside the interface: that
		// would look "not nil" to the caller's check.
		return nil, func() {}, nil
	case "local":
		local, err := NewLocal(cfg.Dir)
		if err != nil {
			return nil, nil, fmt.Errorf("open local storage: %w", err)
		}

		return local, func() { _ = local.Close() }, nil
	case "r2":
		r2, err := NewR2(R2Config{
			Endpoint:        cfg.R2Endpoint,
			Bucket:          cfg.R2Bucket,
			AccessKeyID:     cfg.R2AccessKeyID,
			SecretAccessKey: cfg.R2SecretAccessKey,
		})
		if err != nil {
			// NewR2 never puts the keys in its errors.
			return nil, nil, fmt.Errorf("open R2 storage: %w", err)
		}

		// Nothing to release: the client holds no open files.
		return r2, func() {}, nil
	default:
		// LoadConfig already rejects other drivers; this guards a future driver
		// added there but forgotten here.
		return nil, nil, fmt.Errorf("unsupported storage driver %q", cfg.Driver)
	}
}
