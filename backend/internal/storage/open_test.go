package storage_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/storage"
)

// fakeEnv builds a getenv function from a map.
func fakeEnv(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func TestLoadConfig(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want storage.Config
	}{
		// Nothing set: documents are disabled.
		{"defaults", nil, storage.Config{}},
		// make exports unset variables as empty strings, which must mean "default".
		{"empty values mean disabled", map[string]string{
			"STORAGE_DRIVER": "", "STORAGE_DIR": "", "R2_BUCKET": "",
		}, storage.Config{}},
		{"local storage", map[string]string{"STORAGE_DRIVER": "local", "STORAGE_DIR": "./data/uploads"}, storage.Config{
			Driver: "local", Dir: "./data/uploads",
		}},
		{"the driver ignores case and spaces", map[string]string{"STORAGE_DRIVER": " LOCAL ", "STORAGE_DIR": "/tmp/up"}, storage.Config{
			Driver: "local", Dir: "/tmp/up",
		}},
		{"r2 storage", map[string]string{
			"STORAGE_DRIVER": "r2", "R2_ENDPOINT": "https://abc.eu.r2.cloudflarestorage.com", "R2_BUCKET": "docs",
			"R2_ACCESS_KEY_ID": "key", "R2_SECRET_ACCESS_KEY": "secret",
		}, storage.Config{
			Driver:     "r2",
			R2Endpoint: "https://abc.eu.r2.cloudflarestorage.com", R2Bucket: "docs",
			R2AccessKeyID: "key", R2SecretAccessKey: "secret",
		}},
		{"r2 values are trimmed", map[string]string{
			"STORAGE_DRIVER": "R2", "R2_ENDPOINT": " https://abc.eu.r2.cloudflarestorage.com ", "R2_BUCKET": " docs ",
			"R2_ACCESS_KEY_ID": " key ", "R2_SECRET_ACCESS_KEY": " secret ",
		}, storage.Config{
			Driver:     "r2",
			R2Endpoint: "https://abc.eu.r2.cloudflarestorage.com", R2Bucket: "docs",
			R2AccessKeyID: "key", R2SecretAccessKey: "secret",
		}},
		{"a folder without a driver keeps storage off", map[string]string{"STORAGE_DIR": "/tmp/up"}, storage.Config{
			Dir: "/tmp/up",
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := storage.LoadConfig(fakeEnv(tc.env))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("expected %+v, got %+v", tc.want, got)
			}
		})
	}
}

// A wrong driver must stop the program at startup, and the error must say which
// variable is wrong. A typo must not silently turn documents off.
func TestLoadConfigRejectsAnUnknownDriver(t *testing.T) {
	_, err := storage.LoadConfig(fakeEnv(map[string]string{"STORAGE_DRIVER": "lokal"}))

	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "STORAGE_DRIVER") {
		t.Fatalf("the error should name STORAGE_DRIVER, got %q", err)
	}
}

// The local driver needs a folder; without one the program must refuse to
// start instead of writing files to a place nobody chose.
func TestLoadConfigLocalNeedsAFolder(t *testing.T) {
	_, err := storage.LoadConfig(fakeEnv(map[string]string{"STORAGE_DRIVER": "local"}))

	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "STORAGE_DIR") {
		t.Fatalf("the error should name STORAGE_DIR, got %q", err)
	}
}

// The r2 driver needs all four settings; each missing one must be named, so the
// operator knows what to add on the host.
func TestLoadConfigR2NeedsItsSettings(t *testing.T) {
	full := map[string]string{
		"STORAGE_DRIVER":       "r2",
		"R2_ENDPOINT":          "https://abc.eu.r2.cloudflarestorage.com",
		"R2_BUCKET":            "docs",
		"R2_ACCESS_KEY_ID":     "key",
		"R2_SECRET_ACCESS_KEY": "secret",
	}

	for _, missing := range []string{"R2_ENDPOINT", "R2_BUCKET", "R2_ACCESS_KEY_ID", "R2_SECRET_ACCESS_KEY"} {
		t.Run(missing, func(t *testing.T) {
			env := map[string]string{}
			for k, v := range full {
				env[k] = v
			}
			env[missing] = "  "

			_, err := storage.LoadConfig(fakeEnv(env))

			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), missing) {
				t.Fatalf("the error should name %s, got %q", missing, err)
			}
		})
	}
}

// A wrong setting's error message must never carry the secret: errors go to the logs.
func TestLoadConfigErrorsDoNotLeakTheR2Secret(t *testing.T) {
	_, err := storage.LoadConfig(fakeEnv(map[string]string{
		"STORAGE_DRIVER": "r2", "R2_SECRET_ACCESS_KEY": "super-secret-value",
	}))

	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "super-secret-value") {
		t.Fatalf("the error leaks the secret: %q", err)
	}
}

func TestOpen(t *testing.T) {
	t.Run("documents disabled gives no storage", func(t *testing.T) {
		st, closeStorage, err := storage.Open(storage.Config{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer closeStorage()

		// A plain == nil check: a nil *Local wrapped in the interface would fail it.
		if st != nil {
			t.Fatalf("expected a nil storage, got %T", st)
		}
	})

	t.Run("local gives a working storage", func(t *testing.T) {
		st, closeStorage, err := storage.Open(storage.Config{Driver: "local", Dir: t.TempDir()})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer closeStorage()

		if st == nil {
			t.Fatal("expected a storage")
		}
	})

	t.Run("r2 gives a storage without calling the network", func(t *testing.T) {
		st, closeStorage, err := storage.Open(storage.Config{
			Driver: "r2", R2Endpoint: "https://abc.eu.r2.cloudflarestorage.com", R2Bucket: "docs",
			R2AccessKeyID: "key", R2SecretAccessKey: "secret",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer closeStorage()

		if st == nil {
			t.Fatal("expected a storage")
		}
		// It can give out download links, which the document service needs.
		if _, ok := st.(storage.Presigner); !ok {
			t.Fatalf("the r2 storage must be a storage.Presigner, got %T", st)
		}
	})

	t.Run("a bad r2 endpoint is an error that does not leak the secret", func(t *testing.T) {
		_, _, err := storage.Open(storage.Config{
			Driver: "r2", R2Endpoint: "ftp://nope", R2Bucket: "docs",
			R2AccessKeyID: "key", R2SecretAccessKey: "super-secret-value",
		})

		if err == nil {
			t.Fatal("expected an error")
		}
		if strings.Contains(err.Error(), "super-secret-value") {
			t.Fatalf("the error leaks the secret: %q", err)
		}
	})

	t.Run("an unknown driver is an error", func(t *testing.T) {
		if _, _, err := storage.Open(storage.Config{Driver: "tape"}); err == nil {
			t.Fatal("expected an error")
		}
	})
}
