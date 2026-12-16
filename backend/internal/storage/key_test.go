package storage_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/storage"
)

// Both have letters, so turning them into upper case really changes them.
const (
	tenantID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	docID    = "11111111-2222-3333-4444-55555555555a"
)

func TestKey(t *testing.T) {
	got := storage.Key(uuid.MustParse(tenantID), uuid.MustParse(docID))

	if want := tenantID + "/" + docID; got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
	// A key we build must always be accepted by the validation.
	if err := storage.ValidateKey(got); err != nil {
		t.Fatalf("a built key must be valid: %v", err)
	}
}

func TestValidateKey(t *testing.T) {
	valid := []string{
		tenantID + "/" + docID,
		uuid.NewString() + "/" + uuid.NewString(),
	}
	for _, key := range valid {
		if err := storage.ValidateKey(key); err != nil {
			t.Errorf("%q should be valid, got %v", key, err)
		}
	}

	// Anything that is not exactly "<uuid>/<uuid>" in canonical form is refused.
	// This is what keeps user input and path tricks out of file paths.
	invalid := map[string]string{
		"empty":                  "",
		"path traversal":         "../../etc/passwd",
		"traversal in the id":    tenantID + "/..",
		"traversal with a uuid":  "../" + docID,
		"plain words":            "a/b",
		"only a tenant":          tenantID,
		"only a tenant, slash":   tenantID + "/",
		"leading slash":          "/" + tenantID + "/" + docID,
		"trailing slash":         tenantID + "/" + docID + "/",
		"three parts":            tenantID + "/" + docID + "/extra",
		"upper case":             strings.ToUpper(tenantID) + "/" + docID,
		"no dashes":              strings.ReplaceAll(tenantID, "-", "") + "/" + docID,
		"braces":                 "{" + tenantID + "}/" + docID,
		"urn prefix":             "urn:uuid:" + tenantID + "/" + docID,
		"backslash":              tenantID + "\\" + docID,
		"windows drive":          "C:\\Windows\\" + docID,
		"nul byte":               tenantID + "/" + docID + "\x00",
		"space":                  tenantID + "/" + docID + " ",
		"newline":                tenantID + "/" + docID + "\n",
		"url encoded traversal":  "%2e%2e/" + docID,
		"second part with dot":   tenantID + "/" + docID + ".pdf",
		"first part is not uuid": "tenant/" + docID,
	}
	for name, key := range invalid {
		err := storage.ValidateKey(key)

		if !errors.Is(err, storage.ErrInvalidKey) {
			t.Errorf("%s: %q should give ErrInvalidKey, got %v", name, key, err)
		}
	}
}
