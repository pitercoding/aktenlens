package analyze_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// cosine is 1 for two vectors with the same direction and 0 for unrelated ones.
func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}

	return dot / math.Sqrt(na*nb)
}

func TestFakeEmbedder(t *testing.T) {
	ctx := context.Background()

	t.Run("one vector of the right size per text", func(t *testing.T) {
		fake := analyze.NewFakeEmbedder()

		out, err := fake.Embed(ctx, []string{"first text", "second text"})
		if err != nil {
			t.Fatalf("embed: %v", err)
		}
		if len(out.Vectors) != 2 || len(out.Vectors[0]) != store.EmbeddingDims {
			t.Fatalf("unexpected shape: %d vectors", len(out.Vectors))
		}
		if out.Usage.InputTokens <= 0 || fake.Model() == "" || fake.Calls() != 1 {
			t.Fatalf("unexpected usage %+v, model %q, calls %d", out.Usage, fake.Model(), fake.Calls())
		}
	})

	// What makes search tests meaningful: shared words mean closer vectors.
	t.Run("texts with words in common are closer", func(t *testing.T) {
		out, err := analyze.NewFakeEmbedder().Embed(ctx, []string{
			"What is the notice period?",
			"The NOTICE period is 90 days.",
			"Bananas grow in warm countries.",
			"What is the notice period?",
		})
		if err != nil {
			t.Fatalf("embed: %v", err)
		}

		question, near, far, same := out.Vectors[0], out.Vectors[1], out.Vectors[2], out.Vectors[3]
		if cosine(question, near) <= cosine(question, far) {
			t.Fatalf("near %f must beat far %f", cosine(question, near), cosine(question, far))
		}
		if cosine(question, same) < 0.999 {
			t.Fatalf("the same text must give the same vector")
		}
	})

	// A vector of only zeros has no direction, and the distance would be NaN.
	t.Run("a text with no words still has a direction", func(t *testing.T) {
		out, err := analyze.NewFakeEmbedder().Embed(ctx, []string{"---"})
		if err != nil {
			t.Fatalf("embed: %v", err)
		}
		if got := cosine(out.Vectors[0], out.Vectors[0]); math.IsNaN(got) {
			t.Fatal("the vector is all zeros")
		}
	})

	t.Run("can be told to fail", func(t *testing.T) {
		fake := analyze.NewFakeEmbedder()
		fake.Err = analyze.ErrUnavailable

		if _, err := fake.Embed(ctx, []string{"x"}); !errors.Is(err, analyze.ErrUnavailable) {
			t.Fatalf("got %v", err)
		}
	})
}

// embeddingsBody builds an answer of the embeddings API with n vectors.
func embeddingsBody(n int, mutate func(data []map[string]any) []map[string]any) string {
	data := []map[string]any{}
	for i := range n {
		vector := make([]float64, store.EmbeddingDims)
		vector[i] = 0.123456789
		data = append(data, map[string]any{"index": i, "embedding": vector})
	}
	if mutate != nil {
		data = mutate(data)
	}

	raw, _ := json.Marshal(map[string]any{"data": data, "usage": map[string]any{"prompt_tokens": 77}})

	return string(raw)
}

func embedder(t *testing.T, handler http.HandlerFunc) *analyze.OpenAIEmbedder {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	client, err := analyze.NewOpenAIEmbedder(analyze.Config{
		Provider:       analyze.ProviderOpenAI,
		OpenAIKey:      testKey,
		EmbeddingModel: "test-embedding",
		BaseURL:        srv.URL,
		Timeout:        5 * time.Second,
	})
	if err != nil {
		t.Fatalf("new embedder: %v", err)
	}

	return client
}

func TestOpenAIEmbedder(t *testing.T) {
	ctx := context.Background()

	t.Run("sends the texts and reads the vectors in order", func(t *testing.T) {
		var path, auth string
		var body map[string]any

		client := embedder(t, func(w http.ResponseWriter, r *http.Request) {
			path, auth = r.URL.Path, r.Header.Get("Authorization")
			_ = json.NewDecoder(r.Body).Decode(&body)

			// The provider may answer out of order: "index" says which is which.
			reply(http.StatusOK, embeddingsBody(2, func(d []map[string]any) []map[string]any {
				return []map[string]any{d[1], d[0]}
			}))(w, r)
		})

		out, err := client.Embed(ctx, []string{"one", "two"})
		if err != nil {
			t.Fatalf("embed: %v", err)
		}

		if path != "/embeddings" || auth != "Bearer "+testKey {
			t.Fatalf("unexpected request: %s %q", path, auth)
		}
		input, _ := body["input"].([]any)
		if body["model"] != "test-embedding" || len(input) != 2 || input[0] != "one" ||
			body["dimensions"] != float64(store.EmbeddingDims) {
			t.Fatalf("unexpected body: %v", body)
		}
		if out.Vectors[0][0] == 0 || out.Vectors[1][1] == 0 {
			t.Fatal("the vectors are in the wrong order")
		}
		if out.Usage.InputTokens != 77 || client.Model() != "test-embedding" {
			t.Fatalf("unexpected usage %+v or model %q", out.Usage, client.Model())
		}
	})

	// A full document is bigger than the limit of a chat answer (1 MiB).
	t.Run("accepts the biggest batch we send", func(t *testing.T) {
		client := embedder(t, func(w http.ResponseWriter, r *http.Request) {
			data := []map[string]any{}
			for i := range analyze.MaxEmbedTexts {
				vector := make([]float64, store.EmbeddingDims)
				for j := range vector {
					vector[j] = -0.0123456789012345
				}
				data = append(data, map[string]any{"index": i, "embedding": vector})
			}
			raw, _ := json.Marshal(map[string]any{"data": data})
			reply(http.StatusOK, string(raw))(w, r)
		})

		texts := make([]string, analyze.MaxEmbedTexts)
		for i := range texts {
			texts[i] = "text"
		}

		if _, err := client.Embed(ctx, texts); err != nil {
			t.Fatalf("embed: %v", err)
		}
	})

	t.Run("refuses bad input without calling the provider", func(t *testing.T) {
		client := embedder(t, func(http.ResponseWriter, *http.Request) {
			t.Error("the provider must not be called")
		})

		for name, texts := range map[string][]string{
			"no text":       nil,
			"an empty text": {"ok", "  "},
			"too many":      strings.Split(strings.Repeat("a,", analyze.MaxEmbedTexts)+"a", ","),
		} {
			if _, err := client.Embed(ctx, texts); !errors.Is(err, analyze.ErrRejected) {
				t.Errorf("%s: got %v", name, err)
			}
		}
	})

	t.Run("an unusable answer is invalid", func(t *testing.T) {
		cases := map[string]func(d []map[string]any) []map[string]any{
			"a vector is missing": func(d []map[string]any) []map[string]any { return d[:1] },
			"a repeated index": func(d []map[string]any) []map[string]any {
				d[1]["index"] = 0

				return d
			},
			"an index out of range": func(d []map[string]any) []map[string]any {
				d[1]["index"] = 5

				return d
			},
			"the wrong size": func(d []map[string]any) []map[string]any {
				d[1]["embedding"] = []float64{1, 2, 3}

				return d
			},
			"only zeros": func(d []map[string]any) []map[string]any {
				d[1]["embedding"] = make([]float64, store.EmbeddingDims)

				return d
			},
		}

		for name, mutate := range cases {
			t.Run(name, func(t *testing.T) {
				client := embedder(t, reply(http.StatusOK, embeddingsBody(2, mutate)))

				if _, err := client.Embed(ctx, []string{"one", "two"}); !errors.Is(err, analyze.ErrInvalidResult) {
					t.Fatalf("got %v", err)
				}
			})
		}
	})

	t.Run("provider errors are sorted like the chat ones", func(t *testing.T) {
		for status, want := range map[int]error{
			429: analyze.ErrUnavailable,
			500: analyze.ErrUnavailable,
			401: analyze.ErrConfig,
			400: analyze.ErrRejected,
		} {
			client := embedder(t, reply(status, `{"error":{"message":"SECRET-SALARY-4200"}}`))

			_, err := client.Embed(ctx, []string{documentText})
			if !errors.Is(err, want) {
				t.Errorf("status %d: got %v, want %v", status, err, want)
			}
			if err != nil && (strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), testKey)) {
				t.Errorf("status %d: the error leaks: %v", status, err)
			}
		}
	})

	t.Run("a stopped context is not a provider failure", func(t *testing.T) {
		client := embedder(t, reply(http.StatusOK, embeddingsBody(1, nil)))
		canceled, cancel := context.WithCancel(ctx)
		cancel()

		_, err := client.Embed(canceled, []string{"one"})
		if !errors.Is(err, context.Canceled) || errors.Is(err, analyze.ErrUnavailable) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestLoadConfigEmbeddingModel(t *testing.T) {
	load := func(t *testing.T, value string) (analyze.Config, error) {
		t.Helper()

		env := map[string]string{
			"LLM_PROVIDER":           "openai",
			"OPENAI_API_KEY":         testKey,
			"OPENAI_MODEL":           "gpt-4o-mini",
			"OPENAI_EMBEDDING_MODEL": value,
		}

		return analyze.LoadConfig(func(name string) string { return env[name] })
	}

	if cfg, err := load(t, ""); err != nil || cfg.EmbeddingModel != "text-embedding-3-small" {
		t.Fatalf("default: got %q (err %v)", cfg.EmbeddingModel, err)
	}
	if cfg, err := load(t, "text-embedding-3-large"); err != nil || cfg.EmbeddingModel != "text-embedding-3-large" {
		t.Fatalf("set: got %q (err %v)", cfg.EmbeddingModel, err)
	}
	for _, bad := range []string{"two words", strings.Repeat("m", 101)} {
		if _, err := load(t, bad); err == nil || !strings.Contains(err.Error(), "OPENAI_EMBEDDING_MODEL") {
			t.Fatalf("%q must be refused, got %v", bad, err)
		}
	}
}

func TestOpenEmbedder(t *testing.T) {
	fake, err := analyze.OpenEmbedder(analyze.Config{Provider: analyze.ProviderFake})
	if _, ok := fake.(*analyze.FakeEmbedder); err != nil || !ok {
		t.Fatalf("expected the fake, got %T (err %v)", fake, err)
	}
	if _, err := analyze.OpenEmbedder(analyze.Config{Provider: analyze.ProviderOpenAI}); err == nil {
		t.Fatal("an incomplete config must be refused")
	}
}
