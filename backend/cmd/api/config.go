package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// maxTrustedProxyHops is a sanity limit. Nobody has ten reverse proxies in
// front of this API, so a bigger number is a typo.
const maxTrustedProxyHops = 10

// config holds the settings that come from environment variables and that
// change how the API behaves. (DATABASE_URL and PORT are read in main.)
type config struct {
	// SecureCookies makes the session cookie HTTPS-only. True by default:
	// forgetting the variable must never weaken production.
	SecureCookies bool

	// TrustedProxyHops is how many reverse proxies of ours sit in front of the
	// API. It decides how the client address is read (see platform.ClientIP).
	TrustedProxyHops int

	// TrustedOrigins are other origins (for example a frontend on another
	// domain) allowed to call state-changing endpoints (see platform.CSRFProtection).
	TrustedOrigins []string

	// StorageDriver says where uploaded files live: "" (documents disabled),
	// "local" (a folder on disk, development) or "r2" (Cloudflare R2).
	StorageDriver string

	// StorageDir is the folder used by the "local" driver.
	StorageDir string

	// The "r2" driver settings. R2SecretAccessKey is a secret: it must never be
	// printed or put in an error message.
	R2Endpoint        string
	R2Bucket          string
	R2AccessKeyID     string
	R2SecretAccessKey string
}

// loadConfig reads and validates the settings. getenv is os.Getenv in
// production and a fake in tests. A wrong value is an error, so the API
// refuses to start instead of running with a setting nobody intended.
func loadConfig(getenv func(string) string) (config, error) {
	var (
		cfg config
		err error
	)

	if cfg.SecureCookies, err = parseSecureCookies(getenv("COOKIE_SECURE")); err != nil {
		return config{}, fmt.Errorf("COOKIE_SECURE: %w", err)
	}

	if cfg.TrustedProxyHops, err = parseTrustedProxyHops(getenv("TRUSTED_PROXY_HOPS")); err != nil {
		return config{}, fmt.Errorf("TRUSTED_PROXY_HOPS: %w", err)
	}

	cfg.TrustedOrigins = parseList(getenv("TRUSTED_ORIGINS"))

	if cfg.StorageDriver, err = parseStorageDriver(getenv("STORAGE_DRIVER")); err != nil {
		return config{}, fmt.Errorf("STORAGE_DRIVER: %w", err)
	}

	cfg.StorageDir = strings.TrimSpace(getenv("STORAGE_DIR"))
	if cfg.StorageDriver == "local" && cfg.StorageDir == "" {
		return config{}, errors.New("STORAGE_DIR: is required when STORAGE_DRIVER=local")
	}

	cfg.R2Endpoint = strings.TrimSpace(getenv("R2_ENDPOINT"))
	cfg.R2Bucket = strings.TrimSpace(getenv("R2_BUCKET"))
	cfg.R2AccessKeyID = strings.TrimSpace(getenv("R2_ACCESS_KEY_ID"))
	cfg.R2SecretAccessKey = strings.TrimSpace(getenv("R2_SECRET_ACCESS_KEY"))

	if cfg.StorageDriver == "r2" {
		// Only the variable names go in the messages, never the values.
		required := []struct{ name, value string }{
			{"R2_ENDPOINT", cfg.R2Endpoint},
			{"R2_BUCKET", cfg.R2Bucket},
			{"R2_ACCESS_KEY_ID", cfg.R2AccessKeyID},
			{"R2_SECRET_ACCESS_KEY", cfg.R2SecretAccessKey},
		}
		for _, r := range required {
			if r.value == "" {
				return config{}, fmt.Errorf("%s: is required when STORAGE_DRIVER=r2", r.name)
			}
		}
	}

	return cfg, nil
}

// parseSecureCookies accepts only "true" or "false" (any case). Empty means
// the safe default: true.
func parseSecureCookies(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("must be true or false (got %q)", value)
	}
}

// parseTrustedProxyHops accepts a whole number from 0 to maxTrustedProxyHops.
// Empty means 0: clients connect directly and X-Forwarded-For is ignored.
func parseTrustedProxyHops(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}

	n, err := strconv.Atoi(value)
	if err != nil || n < 0 || n > maxTrustedProxyHops {
		return 0, fmt.Errorf("must be a whole number from 0 to %d (got %q)", maxTrustedProxyHops, value)
	}

	return n, nil
}

// parseList splits a comma-separated list, trimming spaces and ignoring empty
// items. It returns nil for an empty list. The items themselves are validated
// where they are used.
func parseList(value string) []string {
	var items []string

	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}

	return items
}

// parseStorageDriver accepts "" (documents disabled), "local" or "r2", any
// case. Anything else is an error: a typo must not silently turn the feature
// off.
func parseStorageDriver(value string) (string, error) {
	driver := strings.ToLower(strings.TrimSpace(value))

	switch driver {
	case "", "local", "r2":
		return driver, nil
	default:
		return "", fmt.Errorf("unknown driver %q (use \"local\" or \"r2\", or leave empty to disable documents)", value)
	}
}
