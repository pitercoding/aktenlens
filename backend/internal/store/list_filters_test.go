package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// addExtraction saves what the AI would have found: the type and, maybe, the
// end date. The other fields do not matter for the filters.
func addExtraction(t *testing.T, q *store.Queries, doc store.Document, docType string, end *time.Time) {
	t.Helper()

	_, err := q.UpsertExtraction(context.Background(), store.UpsertExtractionParams{
		DocumentID: doc.ID,
		TenantID:   doc.TenantID,
		DocType:    docType,
		Parties:    []byte(`[]`),
		EndDate:    end,
		Raw:        []byte(`{}`),
		Model:      "fake",
	})
	if err != nil {
		t.Fatalf("save the extraction of %s: %v", doc.Filename, err)
	}
}

func TestListDocumentsByExtraction(t *testing.T) {
	ctx := context.Background()
	q, pool, tenantID, userID := documentsWorld(t)

	// Created one hour apart, so the order (newest first) is predictable.
	start := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)

	oldContract := newDocument(t, q, tenantID, userID, "old-contract.pdf", 1)
	setCreatedAt(t, pool, oldContract.ID, start)
	addExtraction(t, q, oldContract, "contract", date(2027, time.January, 10))

	newContract := newDocument(t, q, tenantID, userID, "new-contract.pdf", 2)
	setCreatedAt(t, pool, newContract.ID, start.Add(time.Hour))
	addExtraction(t, q, newContract, "contract", date(2027, time.June, 30))

	invoice := newDocument(t, q, tenantID, userID, "invoice.pdf", 3)
	setCreatedAt(t, pool, invoice.ID, start.Add(2*time.Hour))
	addExtraction(t, q, invoice, "invoice", nil)

	// No extraction yet: it must show up only when no filter asks for one.
	pending := newDocument(t, q, tenantID, userID, "pending.pdf", 4)
	setCreatedAt(t, pool, pending.ID, start.Add(3*time.Hour))

	if _, err := q.MarkDocumentFailed(ctx, store.MarkDocumentFailedParams{TenantID: tenantID, ID: newContract.ID}); err != nil {
		t.Fatalf("mark as failed: %v", err)
	}

	// Another tenant has a document that matches the filters below.
	other := newTenant(t, q, "Other GmbH")
	bob := newMember(t, q, other.ID, "bob@example.com", "owner")
	foreign := newDocument(t, q, other.ID, bob.ID, "foreign.pdf", 5)
	addExtraction(t, q, foreign, "contract", date(2027, time.January, 10))

	list := func(t *testing.T, params store.ListDocumentsParams) []string {
		t.Helper()

		rows, err := q.ListDocuments(ctx, params)
		if err != nil {
			t.Fatalf("list: %v", err)
		}

		names := []string{}
		for _, row := range rows {
			names = append(names, row.Filename)
		}

		return names
	}

	contract := "contract"
	failed := "failed"

	tests := []struct {
		name   string
		params store.ListDocumentsParams
		want   []string
	}{
		{
			name:   "no filter lists everything of the tenant",
			params: store.ListDocumentsParams{},
			want:   []string{"pending.pdf", "invoice.pdf", "new-contract.pdf", "old-contract.pdf"},
		},
		{
			name:   "by type",
			params: store.ListDocumentsParams{DocType: &contract},
			want:   []string{"new-contract.pdf", "old-contract.pdf"},
		},
		{
			name:   "expires before",
			params: store.ListDocumentsParams{ExpiresBefore: date(2027, time.March, 1)},
			want:   []string{"old-contract.pdf"},
		},
		{
			name:   "expires after",
			params: store.ListDocumentsParams{ExpiresAfter: date(2027, time.March, 1)},
			want:   []string{"new-contract.pdf"},
		},
		{
			name:   "the day itself is not before",
			params: store.ListDocumentsParams{ExpiresBefore: date(2027, time.January, 10)},
			want:   []string{},
		},
		{
			name:   "the day itself is not after",
			params: store.ListDocumentsParams{ExpiresAfter: date(2027, time.June, 30)},
			want:   []string{},
		},
		{
			name: "a window of dates",
			params: store.ListDocumentsParams{
				ExpiresAfter:  date(2027, time.January, 1),
				ExpiresBefore: date(2027, time.February, 1),
			},
			want: []string{"old-contract.pdf"},
		},
		{
			name:   "together with the status filter",
			params: store.ListDocumentsParams{DocType: &contract, Status: &failed},
			want:   []string{"new-contract.pdf"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.params.TenantID = tenantID
			tt.params.RowLimit = 100

			if got := list(t, tt.params); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}

	t.Run("another tenant sees only its own", func(t *testing.T) {
		got := list(t, store.ListDocumentsParams{TenantID: other.ID, DocType: &contract, RowLimit: 100})

		if want := []string{"foreign.pdf"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("the next page keeps the filter", func(t *testing.T) {
		after := start.Add(time.Hour) // the position of new-contract.pdf

		got := list(t, store.ListDocumentsParams{
			TenantID:       tenantID,
			DocType:        &contract,
			AfterCreatedAt: &after,
			AfterID:        &newContract.ID,
			RowLimit:       1,
		})

		if want := []string{"old-contract.pdf"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}
