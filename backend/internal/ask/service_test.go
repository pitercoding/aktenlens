package ask_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/ask"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

var (
	now   = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	today = time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
)

type person struct{ tenantID, userID uuid.UUID }

type world struct {
	pool     *pgxpool.Pool
	q        *store.Queries
	embedder *analyze.FakeEmbedder
	answerer *analyze.FakeAnswerer
	svc      *ask.Service
	alice    person
	seed     byte
}

func newPerson(t *testing.T, q *store.Queries, company, email string) person {
	t.Helper()
	ctx := context.Background()

	tenant, err := q.CreateTenant(ctx, company)
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	user, err := q.CreateUser(ctx, store.CreateUserParams{Email: email, PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	return person{tenant.ID, user.ID}
}

func newWorld(t *testing.T, dailyCalls, dailyAsks int) *world {
	t.Helper()

	pool := testdb.NewPool(t)
	q := store.New(pool)
	budget, err := analyze.NewBudget(pool, dailyCalls,
		analyze.WithAskLimit(dailyAsks), analyze.WithBudgetClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("new budget: %v", err)
	}

	w := &world{
		pool: pool, q: q,
		embedder: analyze.NewFakeEmbedder(), answerer: analyze.NewFakeAnswerer(),
		alice: newPerson(t, q, "Acme GmbH", "alice@example.com"),
	}
	w.svc = ask.NewService(pool, w.embedder, w.answerer, budget)

	return w
}

// document saves a searchable document with one chunk per text.
func (w *world) document(t *testing.T, p person, filename string, texts ...string) uuid.UUID {
	t.Helper()
	ctx := context.Background()

	w.seed++
	id := uuid.New()
	_, err := w.q.CreateDocument(ctx, store.CreateDocumentParams{
		ID: id, TenantID: p.tenantID, UploadedBy: p.userID, Filename: filename,
		StorageKey: p.tenantID.String() + "/" + id.String(),
		Sha256:     bytes.Repeat([]byte{w.seed}, 32), SizeBytes: 10,
	})
	if err != nil {
		t.Fatalf("create document: %v", err)
	}

	out, err := analyze.NewFakeEmbedder().Embed(ctx, texts)
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	for i, text := range texts {
		err := w.q.InsertChunk(ctx, store.InsertChunkParams{
			TenantID: p.tenantID, DocumentID: id, Position: int32(i), Content: text,
			Embedding: store.VectorLiteral(out.Vectors[i]), Model: w.embedder.Model(),
		})
		if err != nil {
			t.Fatalf("insert chunk: %v", err)
		}
	}
	if _, err := w.pool.Exec(ctx, `UPDATE documents SET status = 'ready' WHERE id = $1`, id); err != nil {
		t.Fatalf("set ready: %v", err)
	}

	return id
}

func (w *world) ask(question string) (ask.Result, error) {
	return w.svc.Ask(context.Background(), ask.Input{
		TenantID: w.alice.tenantID, UserID: w.alice.userID, Question: question,
	})
}

func (w *world) usage(t *testing.T) store.LlmUsage {
	t.Helper()

	u, err := w.q.GetLLMUsage(context.Background(), store.GetLLMUsageParams{TenantID: w.alice.tenantID, Day: today})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("usage: %v", err)
	}

	return u
}

func (w *world) audits(t *testing.T) (n int) {
	t.Helper()

	err := w.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND user_id = $2 AND action = $3 AND target_id IS NULL`,
		w.alice.tenantID, w.alice.userID, ask.ActionAsked).Scan(&n)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}

	return n
}

func TestAsk(t *testing.T) {
	t.Run("answers from the nearest excerpt and cites it", func(t *testing.T) {
		w := newWorld(t, 20, 20)
		doc := w.document(t, w.alice, "contract.pdf",
			"Bananas grow in warm countries.", "The notice period is 90 days.")

		got, err := w.ask("  What is the notice period?  ")
		if err != nil {
			t.Fatalf("ask: %v", err)
		}

		if !got.Answered || got.Answer == "" || len(got.Citations) != 1 {
			t.Fatalf("unexpected result: %+v", got)
		}
		want := ask.Citation{DocumentID: doc, Filename: "contract.pdf", Excerpt: "The notice period is 90 days."}
		if got.Citations[0] != want {
			t.Fatalf("got citation %+v, want %+v", got.Citations[0], want)
		}

		question, excerpts := w.answerer.LastRequest()
		if question != "What is the notice period?" || len(excerpts) != 2 {
			t.Fatalf("unexpected request: %q %v", question, excerpts)
		}

		u := w.usage(t)
		if u.AskCalls != 1 || u.Calls != 0 || u.InputTokens != 900 || u.OutputTokens != 60 || u.EmbeddingTokens <= 0 {
			t.Fatalf("unexpected usage: %+v", u)
		}
		if n := w.audits(t); n != 1 {
			t.Fatalf("expected 1 audit entry, got %d", n)
		}
	})

	// The most important test of the phase.
	t.Run("never uses or cites another tenant's text", func(t *testing.T) {
		w := newWorld(t, 20, 20)
		w.document(t, w.alice, "mine.pdf", "Our office is in Berlin.")
		bob := newPerson(t, w.q, "Other GmbH", "bob@example.com")
		w.document(t, bob, "secret.pdf", "The secret salary of the director is 4200.")

		got, err := w.ask("What is the secret salary of the director?")
		if err != nil {
			t.Fatalf("ask: %v", err)
		}

		_, excerpts := w.answerer.LastRequest()
		if !slices.Equal(excerpts, []string{"Our office is in Berlin."}) {
			t.Fatalf("foreign text reached the AI: %q", excerpts)
		}
		for _, c := range got.Citations {
			if c.Filename != "mine.pdf" {
				t.Fatalf("foreign citation: %+v", c)
			}
		}
	})

	t.Run("sends at most the limit of excerpts", func(t *testing.T) {
		w := newWorld(t, 20, 20)
		var texts []string
		for range analyze.MaxExcerpts + 3 {
			texts = append(texts, "a clause")
		}
		w.document(t, w.alice, "long.pdf", texts...)

		if _, err := w.ask("clause?"); err != nil {
			t.Fatalf("ask: %v", err)
		}
		if _, excerpts := w.answerer.LastRequest(); len(excerpts) != analyze.MaxExcerpts {
			t.Fatalf("got %d excerpts", len(excerpts))
		}
	})

	t.Run("with nothing to search nothing is spent", func(t *testing.T) {
		w := newWorld(t, 20, 20)

		got, err := w.ask("anything?")

		if err != nil || got.Answered || len(got.Citations) != 0 {
			t.Fatalf("unexpected: %+v, %v", got, err)
		}
		if w.embedder.Calls() != 0 || w.answerer.Calls() != 0 || w.usage(t).AskCalls != 0 {
			t.Fatal("no call and no count expected")
		}
	})

	t.Run("an answer the excerpts do not hold has no citations", func(t *testing.T) {
		w := newWorld(t, 20, 20)
		w.document(t, w.alice, "a.pdf", "text")
		w.answerer.Out.Answer = analyze.Answer{}

		got, err := w.ask("unknown?")

		if err != nil || got.Answered || got.Answer != "" || len(got.Citations) != 0 {
			t.Fatalf("unexpected: %+v, %v", got, err)
		}
		if w.usage(t).AskCalls != 1 {
			t.Fatal("the call was made, so it counts")
		}
	})

	t.Run("refuses a bad question before any work", func(t *testing.T) {
		w := newWorld(t, 20, 20)
		w.document(t, w.alice, "a.pdf", "text")

		for name, q := range map[string]string{
			"empty":        "   ",
			"too long":     strings.Repeat("ä", analyze.MaxQuestionChars+1),
			"control char": "a\x00b",
			"bad UTF-8":    "a\xffb",
		} {
			if _, err := w.ask(q); !errors.Is(err, ask.ErrInvalidQuestion) {
				t.Errorf("%s: got %v", name, err)
			}
		}
		if w.embedder.Calls() != 0 {
			t.Fatal("no call expected")
		}
		if _, err := w.ask(strings.Repeat("ä", analyze.MaxQuestionChars)); err != nil {
			t.Fatalf("the longest question must work: %v", err)
		}
	})

	t.Run("stops at the daily limit of questions", func(t *testing.T) {
		w := newWorld(t, 20, 1)
		w.document(t, w.alice, "a.pdf", "text")

		if _, err := w.ask("first?"); err != nil {
			t.Fatalf("first: %v", err)
		}
		if _, err := w.ask("second?"); !errors.Is(err, ask.ErrLimitReached) {
			t.Fatalf("got %v", err)
		}
		if w.answerer.Calls() != 1 || w.embedder.Calls() != 1 {
			t.Fatal("the second question must not reach the AI")
		}
	})

	t.Run("the AI turned off refuses questions", func(t *testing.T) {
		for _, limits := range [][2]int{{0, 20}, {20, 0}} {
			w := newWorld(t, limits[0], limits[1])
			w.document(t, w.alice, "a.pdf", "text")

			if _, err := w.ask("q?"); !errors.Is(err, ask.ErrLimitReached) {
				t.Errorf("limits %v: got %v", limits, err)
			}
		}
	})

	t.Run("a provider that is down gives the question back", func(t *testing.T) {
		for name, break_ := range map[string]func(w *world){
			"embedder": func(w *world) { w.embedder.Err = analyze.ErrUnavailable },
			"answerer": func(w *world) { w.answerer.Err = analyze.ErrConfig },
		} {
			t.Run(name, func(t *testing.T) {
				w := newWorld(t, 20, 20)
				w.document(t, w.alice, "a.pdf", "text")
				break_(w)

				if _, err := w.ask("q?"); !errors.Is(err, ask.ErrUnavailable) {
					t.Fatalf("got %v", err)
				}
				if u := w.usage(t); u.AskCalls != 0 {
					t.Fatalf("the question must not count: %+v", u)
				}
			})
		}
	})

	t.Run("a useless answer is an error and still counts", func(t *testing.T) {
		w := newWorld(t, 20, 20)
		w.document(t, w.alice, "a.pdf", "text")
		w.answerer.Err = analyze.ErrInvalidResult

		if _, err := w.ask("q?"); !errors.Is(err, ask.ErrNoAnswer) {
			t.Fatalf("got %v", err)
		}
		if w.usage(t).AskCalls != 1 {
			t.Fatal("the call was paid")
		}
	})
}
