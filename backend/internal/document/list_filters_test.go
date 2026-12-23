package document_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/document"
)

func TestListEndpointExtractionFilters(t *testing.T) {
	a := newAPIWorld(t)

	// analyzed saves a contract that ends on 2026-12-31.
	contract := a.uploadNamed(t, a.token, "contract.pdf", pdf("1"))
	a.analyzed(t, contract, `["Acme GmbH"]`)
	a.uploadNamed(t, a.token, "pending.pdf", pdf("2"))

	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{"by type", "type=contract", []string{"contract.pdf"}},
		{"by a type nothing has", "type=invoice", []string{}},
		{"expires after", "expires_after=2026-12-30", []string{"contract.pdf"}},
		{"expires after its last day", "expires_after=2026-12-31", []string{}},
		{"expires before", "expires_before=2027-01-01", []string{"contract.pdf"}},
		{"all together", "type=contract&expires_after=2026-12-01&expires_before=2027-02-01", []string{"contract.pdf"}},
		{"empty values do not filter", "type=&expires_after=&expires_before=", []string{"pending.pdf", "contract.pdf"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := a.list(tc.query, a.token)

			requireStatus(t, rec, http.StatusOK)
			if got := items(t, rec); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("another tenant matches nothing", func(t *testing.T) {
		bob := a.signInAs(t, "bob@example.com")

		rec := a.list("type=contract", bob)

		requireStatus(t, rec, http.StatusOK)
		if got := items(t, rec); len(got) != 0 {
			t.Fatalf("Bob must not see Alice's documents, got %v", got)
		}
	})

	t.Run("a bad parameter answers 422 and names the field", func(t *testing.T) {
		bad := []struct {
			name  string
			query string
			field string
		}{
			{"unknown type", "type=bogus", "type"},
			{"type with SQL in it", "type=contract%27+OR+1%3D1", "type"},
			{"a word instead of a date", "expires_after=tomorrow", "expires_after"},
			{"a day that does not exist", "expires_before=2027-02-30", "expires_before"},
			{"a date without zeros", "expires_before=2027-1-5", "expires_before"},
			{"a date with a time", "expires_after=2027-01-05T10:00:00Z", "expires_after"},
		}

		for _, tc := range bad {
			t.Run(tc.name, func(t *testing.T) {
				rec := a.list(tc.query, a.token)

				requireStatus(t, rec, http.StatusUnprocessableEntity)
				fields, _ := decode(t, rec)["errors"].(map[string]any)
				if _, ok := fields[tc.field]; !ok {
					t.Fatalf("expected an error for %q, got %s", tc.field, rec.Body.String())
				}
			})
		}
	})
}

func TestListRefusesAnUnknownType(t *testing.T) {
	w := newWorld(t)

	_, err := w.svc.List(context.Background(), document.ListInput{TenantID: w.tenantID, DocType: "bogus"})

	if !errors.Is(err, document.ErrInvalidType) {
		t.Fatalf("expected ErrInvalidType, got %v", err)
	}
}
