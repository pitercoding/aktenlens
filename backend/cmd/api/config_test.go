package main

import (
	"reflect"
	"strings"
	"testing"
)

// fakeEnv builds a getenv function from a map.
func fakeEnv(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func TestLoadConfig(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want config
	}{
		// Nothing set: the safe production defaults.
		{"defaults", nil, config{SecureCookies: true}},
		// make exports unset variables as empty strings, which must mean "default".
		{"empty values mean the defaults", map[string]string{
			"COOKIE_SECURE": "", "TRUSTED_PROXY_HOPS": "", "TRUSTED_ORIGINS": "",
		}, config{SecureCookies: true}},

		{"cookies off for local HTTP development", map[string]string{"COOKIE_SECURE": "false"}, config{SecureCookies: false}},
		{"cookies explicitly on", map[string]string{"COOKIE_SECURE": "true"}, config{SecureCookies: true}},
		{"case and spaces are ignored", map[string]string{"COOKIE_SECURE": " FALSE "}, config{SecureCookies: false}},

		{"no proxy", map[string]string{"TRUSTED_PROXY_HOPS": "0"}, config{SecureCookies: true, TrustedProxyHops: 0}},
		{"one proxy", map[string]string{"TRUSTED_PROXY_HOPS": "1"}, config{SecureCookies: true, TrustedProxyHops: 1}},
		{"the largest allowed number of proxies", map[string]string{"TRUSTED_PROXY_HOPS": "10"}, config{SecureCookies: true, TrustedProxyHops: 10}},

		{"one trusted origin", map[string]string{"TRUSTED_ORIGINS": "https://app.example.com"}, config{
			SecureCookies: true, TrustedOrigins: []string{"https://app.example.com"},
		}},
		{"several origins, with spaces and a trailing comma", map[string]string{
			"TRUSTED_ORIGINS": " https://app.example.com , http://localhost:3000 ,",
		}, config{
			SecureCookies:  true,
			TrustedOrigins: []string{"https://app.example.com", "http://localhost:3000"},
		}},
		// Storage: off unless asked for.
		{"local storage", map[string]string{"STORAGE_DRIVER": "local", "STORAGE_DIR": "./data/uploads"}, config{
			SecureCookies: true, StorageDriver: "local", StorageDir: "./data/uploads",
		}},
		{"storage driver ignores case and spaces", map[string]string{"STORAGE_DRIVER": " LOCAL ", "STORAGE_DIR": "/tmp/up"}, config{
			SecureCookies: true, StorageDriver: "local", StorageDir: "/tmp/up",
		}},
		{"r2 storage", map[string]string{
			"STORAGE_DRIVER": "r2", "R2_ENDPOINT": "https://abc.eu.r2.cloudflarestorage.com", "R2_BUCKET": "docs",
			"R2_ACCESS_KEY_ID": "key", "R2_SECRET_ACCESS_KEY": "secret",
		}, config{
			SecureCookies: true, StorageDriver: "r2",
			R2Endpoint: "https://abc.eu.r2.cloudflarestorage.com", R2Bucket: "docs",
			R2AccessKeyID: "key", R2SecretAccessKey: "secret",
		}},
		{"r2 values are trimmed", map[string]string{
			"STORAGE_DRIVER": "R2", "R2_ENDPOINT": " https://abc.eu.r2.cloudflarestorage.com ", "R2_BUCKET": " docs ",
			"R2_ACCESS_KEY_ID": " key ", "R2_SECRET_ACCESS_KEY": " secret ",
		}, config{
			SecureCookies: true, StorageDriver: "r2",
			R2Endpoint: "https://abc.eu.r2.cloudflarestorage.com", R2Bucket: "docs",
			R2AccessKeyID: "key", R2SecretAccessKey: "secret",
		}},
		{"a folder without a driver keeps storage off", map[string]string{"STORAGE_DIR": "/tmp/up"}, config{
			SecureCookies: true, StorageDir: "/tmp/up",
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(fakeEnv(tc.env))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("expected %+v, got %+v", tc.want, got)
			}
		})
	}
}

// A wrong setting must stop the API at startup, and the error must say which
// variable is wrong.
func TestLoadConfigRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name     string
		variable string
		value    string
	}{
		{"cookie flag: yes", "COOKIE_SECURE", "yes"},
		{"cookie flag: 1", "COOKIE_SECURE", "1"},
		{"cookie flag: typo", "COOKIE_SECURE", "flase"},

		{"proxies: negative", "TRUSTED_PROXY_HOPS", "-1"},
		{"proxies: not a number", "TRUSTED_PROXY_HOPS", "abc"},
		{"proxies: decimal", "TRUSTED_PROXY_HOPS", "1.5"},
		{"proxies: too many", "TRUSTED_PROXY_HOPS", "11"},

		{"storage driver: typo", "STORAGE_DRIVER", "lokal"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadConfig(fakeEnv(map[string]string{tc.variable: tc.value}))

			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.variable) {
				t.Fatalf("the error should name %s, got %q", tc.variable, err)
			}
		})
	}
}

// The local driver needs a folder; without one the API must refuse to start
// instead of writing files to a place nobody chose.
func TestLoadConfigLocalStorageNeedsAFolder(t *testing.T) {
	_, err := loadConfig(fakeEnv(map[string]string{"STORAGE_DRIVER": "local"}))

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

			_, err := loadConfig(fakeEnv(env))

			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), missing) {
				t.Fatalf("the error should name %s, got %q", missing, err)
			}
		})
	}
}

// A wrong error message must never carry the secret: errors go to the logs.
func TestLoadConfigErrorsDoNotLeakTheR2Secret(t *testing.T) {
	_, err := loadConfig(fakeEnv(map[string]string{
		"STORAGE_DRIVER": "r2", "R2_SECRET_ACCESS_KEY": "super-secret-value",
	}))

	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "super-secret-value") {
		t.Fatalf("the error leaks the secret: %q", err)
	}
}
