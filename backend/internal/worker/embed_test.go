package worker_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/jobs"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// embedWorld is a world with an Embed handler wired to a fake embedder.
type embedWorld struct {
	*analyzeWorld
	embedder *analyze.FakeEmbedder
	embed    *worker.Embed
}

func newEmbedWorld(t *testing.T, dailyLimit int) *embedWorld {
	t.Helper()

	w := newAnalyzeWorld(t, dailyLimit)
	embedder := analyze.NewFakeEmbedder()

	return &embedWorld{analyzeWorld: w, embedder: embedder, embed: worker.NewEmbed(w.pool, embedder, w.budget)}
}

// analyzed makes a document that is ready for the embeddings: it has its text
// and its status is analyzed, like the analyze job leaves it.
func (w *embedWorld) analyzed(t *testing.T, text string) store.Document {
	t.Helper()

	doc := w.textExtracted(t, text)

	n, err := w.q.MarkDocumentAnalyzed(context.Background(), store.MarkDocumentAnalyzedParams{TenantID: w.tenantID, ID: doc.ID})
	if err != nil || n != 1 {
		t.Fatalf("mark analyzed: %d rows, err %v", n, err)
	}

	return doc
}

func (w *embedWorld) claimEmbed(t *testing.T, doc store.Document) jobs.Job {
	t.Helper()
	ctx := context.Background()

	if _, err := jobs.Enqueue(ctx, w.q, jobs.EnqueueInput{
		TenantID: w.tenantID, DocumentID: doc.ID, Kind: jobs.KindEmbed,
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	job, err := jobs.NewQueue(w.pool).Claim(ctx)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if job.Kind != jobs.KindEmbed {
		t.Fatalf("claimed a %s job", job.Kind)
	}

	return job
}

// chunks returns the saved pieces of a document, in order.
func (w *embedWorld) chunks(t *testing.T, id uuid.UUID) []string {
	t.Helper()

	rows, err := w.pool.Query(context.Background(),
		`SELECT content FROM chunks WHERE document_id = $1 AND model = 'fake-embedding' ORDER BY position`, id)
	if err != nil {
		t.Fatalf("read chunks: %v", err)
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, content)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read chunks: %v", err)
	}

	return out
}

// longText is big enough to give several chunks.
var longText = strings.Repeat("The notice period of this agreement is ninety days. ", 100)

func TestEmbedSuccess(t *testing.T) {
	ctx := context.Background()

	t.Run("saves the chunks, moves the document to ready and records it", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		doc := w.analyzed(t, longText)

		if err := w.embed.Handle(ctx, w.claimEmbed(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}

		want := extract.SplitChunks(longText)
		got := w.chunks(t, doc.ID)
		if len(want) < 2 || len(got) != len(want) || got[0] != want[0] {
			t.Fatalf("expected %d chunks, got %d", len(want), len(got))
		}
		if status := w.status(t, doc.ID); status != "ready" {
			t.Fatalf("expected ready, got %q", status)
		}
		if n := w.audit(t, worker.ActionEmbedded, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
		// Only tokens: no call of the daily limit is used.
		u, ok := w.usage(t)
		if !ok || u.EmbeddingTokens <= 0 || u.Calls != 0 || u.AskCalls != 0 {
			t.Fatalf("unexpected usage: %+v (found %v)", u, ok)
		}
	})

	t.Run("running the same job twice does not pay twice", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		doc := w.analyzed(t, longText)
		job := w.claimEmbed(t, doc)

		for run := range 2 {
			if err := w.embed.Handle(ctx, job); err != nil {
				t.Fatalf("run %d: %v", run+1, err)
			}
		}

		if w.embedder.Calls() != 1 {
			t.Fatalf("expected 1 call, got %d", w.embedder.Calls())
		}
		if n := w.audit(t, worker.ActionEmbedded, doc.ID); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
	})

	// A document that goes through again (reprocess) must not keep old pieces.
	t.Run("replaces the chunks of an earlier run", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		doc := w.analyzed(t, "the only text")

		if _, err := w.pool.Exec(ctx,
			`INSERT INTO chunks (tenant_id, document_id, position, content, embedding, model)
			 VALUES ($1, $2, 7, 'old piece', $3::vector, 'fake-embedding')`,
			w.tenantID, doc.ID, store.VectorLiteral(oneHot())); err != nil {
			t.Fatalf("insert: %v", err)
		}

		if err := w.embed.Handle(ctx, w.claimEmbed(t, doc)); err != nil {
			t.Fatalf("handle: %v", err)
		}

		if got := w.chunks(t, doc.ID); len(got) != 1 || got[0] != "the only text" {
			t.Fatalf("unexpected chunks: %q", got)
		}
	})
}

func oneHot() []float32 {
	v := make([]float32, store.EmbeddingDims)
	v[0] = 1

	return v
}

func TestEmbedFailures(t *testing.T) {
	ctx := context.Background()

	// nothingSaved checks that a failed run left no trace.
	nothingSaved := func(t *testing.T, w *embedWorld, id uuid.UUID, status string) {
		t.Helper()

		if n := len(w.chunks(t, id)); n != 0 {
			t.Fatalf("expected no chunks, got %d", n)
		}
		if got := w.status(t, id); got != status {
			t.Fatalf("expected %s, got %s", status, got)
		}
	}

	t.Run("a provider that is down is retried and the document waits", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		doc := w.analyzed(t, longText)
		w.embedder.Err = analyze.ErrUnavailable

		err := w.embed.Handle(ctx, w.claimEmbed(t, doc))

		if !errors.Is(err, analyze.ErrUnavailable) || errors.Is(err, jobs.ErrPermanent) {
			t.Fatalf("expected a retryable error, got %v", err)
		}
		nothingSaved(t, w, doc.ID, "analyzed")
	})

	t.Run("the last attempt marks the document failed", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		doc := w.analyzed(t, longText)
		w.embedder.Err = analyze.ErrUnavailable
		job := w.claimEmbed(t, doc)
		job.Attempt = job.MaxAttempts

		if err := w.embed.Handle(ctx, job); err == nil {
			t.Fatal("expected an error")
		}

		nothingSaved(t, w, doc.ID, "failed")
	})

	for name, providerErr := range map[string]error{
		"a bad answer":       analyze.ErrInvalidResult,
		"a rejected request": analyze.ErrRejected,
	} {
		t.Run(name+" is permanent", func(t *testing.T) {
			w := newEmbedWorld(t, 20)
			doc := w.analyzed(t, longText)
			w.embedder.Err = providerErr

			err := w.embed.Handle(ctx, w.claimEmbed(t, doc))

			if !errors.Is(err, jobs.ErrPermanent) || !errors.Is(err, providerErr) {
				t.Fatalf("got %v", err)
			}
			nothingSaved(t, w, doc.ID, "failed")
		})
	}

	t.Run("with the AI turned off nothing is sent", func(t *testing.T) {
		w := newEmbedWorld(t, 0)
		doc := w.analyzed(t, longText)

		err := w.embed.Handle(ctx, w.claimEmbed(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) || w.embedder.Calls() != 0 {
			t.Fatalf("got %v with %d calls", err, w.embedder.Calls())
		}
		nothingSaved(t, w, doc.ID, "failed")
	})

	t.Run("a document with no text to embed is permanent", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		doc := w.analyzed(t, "   ")

		err := w.embed.Handle(ctx, w.claimEmbed(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) || w.embedder.Calls() != 0 {
			t.Fatalf("got %v with %d calls", err, w.embedder.Calls())
		}
	})

	t.Run("a document that was not analyzed is not embedded", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		doc := w.textExtracted(t, longText)

		err := w.embed.Handle(ctx, w.claimEmbed(t, doc))

		if !errors.Is(err, jobs.ErrPermanent) || w.embedder.Calls() != 0 {
			t.Fatalf("got %v with %d calls", err, w.embedder.Calls())
		}
	})

	t.Run("a job of another tenant finds nothing", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		doc := w.analyzed(t, longText)
		job := w.claimEmbed(t, doc)
		job.TenantID = uuid.New()

		err := w.embed.Handle(ctx, job)

		if !errors.Is(err, jobs.ErrPermanent) || w.embedder.Calls() != 0 {
			t.Fatalf("got %v with %d calls", err, w.embedder.Calls())
		}
		nothingSaved(t, w, doc.ID, "analyzed")
	})

	t.Run("a worker that is stopping leaves the document alone", func(t *testing.T) {
		w := newEmbedWorld(t, 20)
		doc := w.analyzed(t, longText)
		job := w.claimEmbed(t, doc)
		job.Attempt = job.MaxAttempts

		stopped, cancel := context.WithTimeout(ctx, time.Nanosecond)
		defer cancel()
		<-stopped.Done()

		if err := w.embed.Handle(stopped, job); err == nil {
			t.Fatal("expected an error")
		}
		nothingSaved(t, w, doc.ID, "analyzed")
	})
}
