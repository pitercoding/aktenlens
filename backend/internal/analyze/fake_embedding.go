package analyze

import (
	"context"
	"hash/fnv"
	"math"
	"strings"
	"sync"
	"unicode"

	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// fakeEmbeddingModel marks the vectors of the fake, so they are never mixed
// with real ones.
const fakeEmbeddingModel = "fake-embedding"

// FakeEmbedder is an Embedder with no network and no cost. Each word adds to one
// position of the vector (chosen by a hash), so texts that share words are
// close. It knows nothing about meaning, but it is enough to test the search.
type FakeEmbedder struct {
	// Err, when set, is returned instead of the vectors.
	Err error

	mu    sync.Mutex
	calls int
}

// NewFakeEmbedder builds a FakeEmbedder.
func NewFakeEmbedder() *FakeEmbedder { return &FakeEmbedder{} }

// Model names the fake.
func (f *FakeEmbedder) Model() string { return fakeEmbeddingModel }

// Embed counts the call and returns one vector per text.
func (f *FakeEmbedder) Embed(ctx context.Context, texts []string) (Embeddings, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return Embeddings{}, err
	}
	if f.Err != nil {
		return Embeddings{}, f.Err
	}
	if err := checkTexts(texts); err != nil {
		return Embeddings{}, err
	}

	out := Embeddings{Vectors: make([][]float32, len(texts))}
	for i, text := range texts {
		out.Vectors[i] = wordVector(text)
		out.Usage.InputTokens += int64(len(text)/4 + 1)
	}

	return out, nil
}

// Calls is how many times Embed was called.
func (f *FakeEmbedder) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls
}

func wordVector(text string) []float32 {
	v := make([]float32, store.EmbeddingDims)

	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, w := range words {
		h := fnv.New32a()
		_, _ = h.Write([]byte(w)) // never fails
		v[h.Sum32()%store.EmbeddingDims]++
	}
	if len(words) == 0 {
		v[0] = 1
	}

	var sum float64
	for _, n := range v {
		sum += float64(n) * float64(n)
	}
	for i := range v {
		v[i] = float32(float64(v[i]) / math.Sqrt(sum))
	}

	return v
}
