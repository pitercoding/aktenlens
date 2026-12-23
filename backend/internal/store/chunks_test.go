package store_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// vec builds a vector literal that points mostly in the given directions. Two
// vectors with directions in common are close; with none, they are far.
func vec(directions ...int) string {
	v := make([]float32, store.EmbeddingDims)
	for _, d := range directions {
		v[d] = 1
	}

	return store.VectorLiteral(v)
}

func TestVectorLiteral(t *testing.T) {
	got := store.VectorLiteral([]float32{1, -0.5, 0})

	if want := "[1,-0.5,0]"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestChunks(t *testing.T) {
	ctx := context.Background()
	q, pool, tenantID, userID := documentsWorld(t)

	other := newTenant(t, q, "Other GmbH")
	bob := newMember(t, q, other.ID, "bob@example.com", "owner")

	insert := func(doc store.Document, position int32, content, vector, model string) {
		t.Helper()

		err := q.InsertChunk(ctx, store.InsertChunkParams{
			TenantID:   doc.TenantID,
			DocumentID: doc.ID,
			Position:   position,
			Content:    content,
			Embedding:  vector,
			Model:      model,
		})
		if err != nil {
			t.Fatalf("insert chunk: %v", err)
		}
	}
	// ready makes a document searchable, the way the worker will do it.
	ready := func(doc store.Document) {
		t.Helper()

		if _, err := pool.Exec(ctx, `UPDATE documents SET status = 'ready' WHERE id = $1`, doc.ID); err != nil {
			t.Fatalf("set ready: %v", err)
		}
	}
	search := func(tenant uuid.UUID, vector string, limit int32) []string {
		t.Helper()

		rows, err := q.SearchChunks(ctx, store.SearchChunksParams{
			TenantID:  tenant,
			Embedding: vector,
			Model:     "model-a",
			RowLimit:  limit,
		})
		if err != nil {
			t.Fatalf("search: %v", err)
		}

		contents := []string{}
		for _, row := range rows {
			contents = append(contents, row.Content)
		}

		return contents
	}

	contract := newDocument(t, q, tenantID, userID, "contract.pdf", 1)
	insert(contract, 0, "far", vec(10), "model-a")
	insert(contract, 1, "closest", vec(1, 2), "model-a")
	insert(contract, 2, "close", vec(1, 3), "model-a")
	insert(contract, 3, "made by another model", vec(1, 2), "model-b")
	ready(contract)

	unfinished := newDocument(t, q, tenantID, userID, "unfinished.pdf", 2)
	insert(unfinished, 0, "not ready yet", vec(1, 2), "model-a")

	foreign := newDocument(t, q, other.ID, bob.ID, "secret.pdf", 3)
	insert(foreign, 0, "secret of another tenant", vec(1, 2), "model-a")
	ready(foreign)

	t.Run("the nearest come first", func(t *testing.T) {
		got := search(tenantID, vec(1, 2), 10)

		if want := []string{"closest", "close", "far"}; !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("only as many as asked", func(t *testing.T) {
		if got := search(tenantID, vec(1, 2), 1); !slices.Equal(got, []string{"closest"}) {
			t.Fatalf("got %v", got)
		}
	})

	// The most important rule of the search.
	t.Run("another tenant's text is never returned", func(t *testing.T) {
		got := search(other.ID, vec(1, 2), 10)

		if want := []string{"secret of another tenant"}; !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("a result says where it came from and how far it is", func(t *testing.T) {
		rows, err := q.SearchChunks(ctx, store.SearchChunksParams{
			TenantID: tenantID, Embedding: vec(1, 2), Model: "model-a", RowLimit: 1,
		})
		if err != nil || len(rows) != 1 {
			t.Fatalf("search: %v (%d rows)", err, len(rows))
		}

		row := rows[0]
		if row.DocumentID != contract.ID || row.Filename != "contract.pdf" || row.Position != 1 || row.Distance > 0.001 {
			t.Fatalf("unexpected row: %+v", row)
		}
	})

	t.Run("knows if a tenant has something to search", func(t *testing.T) {
		empty := newTenant(t, q, "Empty GmbH")

		for _, tc := range []struct {
			tenant uuid.UUID
			model  string
			want   bool
		}{
			{tenantID, "model-a", true},
			{tenantID, "model-c", false},
			{empty.ID, "model-a", false},
		} {
			got, err := q.HasSearchableChunks(ctx, store.HasSearchableChunksParams{TenantID: tc.tenant, Model: tc.model})
			if err != nil || got != tc.want {
				t.Fatalf("model %s: got %v (err %v), want %v", tc.model, got, err, tc.want)
			}
		}
	})

	t.Run("delete removes only the chunks of that document and tenant", func(t *testing.T) {
		n, err := q.DeleteChunks(ctx, store.DeleteChunksParams{TenantID: other.ID, DocumentID: contract.ID})
		if err != nil || n != 0 {
			t.Fatalf("another tenant must delete nothing, got %d (err %v)", n, err)
		}

		n, err = q.DeleteChunks(ctx, store.DeleteChunksParams{TenantID: tenantID, DocumentID: contract.ID})
		if err != nil || n != 4 {
			t.Fatalf("expected 4 deleted, got %d (err %v)", n, err)
		}
	})
}

func TestMarkDocumentReady(t *testing.T) {
	ctx := context.Background()
	q, pool, tenantID, userID := documentsWorld(t)
	doc := newDocument(t, q, tenantID, userID, "contract.pdf", 1)

	mark := func(tenant uuid.UUID) int64 {
		t.Helper()

		n, err := q.MarkDocumentReady(ctx, store.MarkDocumentReadyParams{TenantID: tenant, ID: doc.ID})
		if err != nil {
			t.Fatalf("mark ready: %v", err)
		}

		return n
	}

	if n := mark(tenantID); n != 0 {
		t.Fatalf("an uploaded document cannot jump to ready")
	}

	if _, err := pool.Exec(ctx, `UPDATE documents SET status = 'analyzed' WHERE id = $1`, doc.ID); err != nil {
		t.Fatalf("set analyzed: %v", err)
	}
	if n := mark(uuid.New()); n != 0 {
		t.Fatalf("another tenant cannot move the document")
	}
	if n := mark(tenantID); n != 1 {
		t.Fatalf("expected the step to happen")
	}
	if n := mark(tenantID); n != 0 {
		t.Fatalf("a repeated step must change nothing")
	}
	if status := documentStatus(t, q, tenantID, doc.ID); status != "ready" {
		t.Fatalf("expected ready, got %s", status)
	}
}

func TestAskAndEmbeddingUsage(t *testing.T) {
	ctx := context.Background()
	q, _, tenantID, _ := documentsWorld(t)
	day := *date(2026, 12, 23)

	ask := func(limit int32) int64 {
		t.Helper()

		n, err := q.ReserveAskCall(ctx, store.ReserveAskCallParams{TenantID: tenantID, Day: day, CallLimit: limit})
		if err != nil {
			t.Fatalf("reserve a question: %v", err)
		}

		return n
	}
	usage := func() store.LlmUsage {
		t.Helper()

		u, err := q.GetLLMUsage(ctx, store.GetLLMUsageParams{TenantID: tenantID, Day: day})
		if err != nil {
			t.Fatalf("usage: %v", err)
		}

		return u
	}

	if n := ask(0); n != 0 {
		t.Fatalf("a limit of 0 refuses the first question")
	}
	for i, want := range []int64{1, 1, 0} {
		if n := ask(2); n != want {
			t.Fatalf("question %d: got %d rows, want %d", i+1, n, want)
		}
	}

	// Questions do not use up the calls that process documents.
	if u := usage(); u.AskCalls != 2 || u.Calls != 0 {
		t.Fatalf("unexpected usage: %+v", u)
	}
	n, err := q.ReserveLLMCall(ctx, store.ReserveLLMCallParams{TenantID: tenantID, Day: day, CallLimit: 1})
	if err != nil || n != 1 {
		t.Fatalf("a document can still be processed, got %d (err %v)", n, err)
	}

	for range 3 {
		if _, err := q.ReleaseAskCall(ctx, store.ReleaseAskCallParams{TenantID: tenantID, Day: day}); err != nil {
			t.Fatalf("release: %v", err)
		}
	}
	if u := usage(); u.AskCalls != 0 || u.Calls != 1 {
		t.Fatalf("release must not go below zero nor touch the other counter: %+v", u)
	}

	// Embeddings have no limit of their own, so the day may not exist yet.
	tomorrow := day.AddDate(0, 0, 1)
	for range 2 {
		if err := q.AddEmbeddingTokens(ctx, store.AddEmbeddingTokensParams{TenantID: tenantID, Day: tomorrow, Tokens: 40}); err != nil {
			t.Fatalf("add tokens: %v", err)
		}
	}
	u, err := q.GetLLMUsage(ctx, store.GetLLMUsageParams{TenantID: tenantID, Day: tomorrow})
	if err != nil || u.EmbeddingTokens != 80 || u.Calls != 0 || u.AskCalls != 0 {
		t.Fatalf("unexpected usage: %+v (err %v)", u, err)
	}
}
