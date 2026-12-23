package analyze

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/pitercoding/aktenlens/backend/internal/store"
)

// An embedding is a list of numbers that stands for the meaning of a text:
// texts about the same thing get vectors that point the same way. The search
// uses it to find the pieces of a document that are about a question.

// MaxEmbedTexts is the most texts in one call. It is above the number of chunks
// of the biggest document (extract.MaxChunks).
const MaxEmbedTexts = 128

// maxEmbeddingBytes is the most we read from an embeddings answer: 128 vectors
// of 1536 numbers written as JSON are about 4 MiB.
const maxEmbeddingBytes = 8 << 20

// Embeddings is what one call gives back.
type Embeddings struct {
	// Vectors has one vector per text, in the same order.
	Vectors [][]float32
	// Usage is the cost. An embedding has input tokens only.
	Usage Usage
}

// Embedder turns texts into vectors. Like Extractor, it is an interface so that
// tests never call a real provider.
type Embedder interface {
	Embed(ctx context.Context, texts []string) (Embeddings, error)
	// Model names the model. It is saved next to each vector, because vectors of
	// different models cannot be compared.
	Model() string
}

// OpenAIEmbedder asks the OpenAI embeddings API.
type OpenAIEmbedder struct {
	api   apiClient
	model string
}

// NewOpenAIEmbedder builds the client.
func NewOpenAIEmbedder(cfg Config) (*OpenAIEmbedder, error) {
	if cfg.EmbeddingModel == "" {
		return nil, errors.New("analyze: the OpenAI embedding model is empty")
	}
	api, err := newAPIClient(cfg)
	if err != nil {
		return nil, err
	}

	return &OpenAIEmbedder{api: api, model: cfg.EmbeddingModel}, nil
}

// Model is the configured model, not the name the provider answers with, so
// that what is saved and what is searched always match.
func (o *OpenAIEmbedder) Model() string { return o.model }

type embeddingRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
	// Dimensions asks for vectors of the size of our database column.
	Dimensions int `json:"dimensions"`
}

type embeddingResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage struct {
		PromptTokens int64 `json:"prompt_tokens"`
	} `json:"usage"`
}

// Embed sends the texts and returns their vectors. The errors are the same as
// those of OpenAI.Extract.
func (o *OpenAIEmbedder) Embed(ctx context.Context, texts []string) (Embeddings, error) {
	if err := checkTexts(texts); err != nil {
		return Embeddings{}, err
	}

	body, err := o.api.post(ctx, "/embeddings",
		embeddingRequest{Model: o.model, Input: texts, Dimensions: store.EmbeddingDims}, maxEmbeddingBytes)
	if err != nil {
		return Embeddings{}, err
	}

	var resp embeddingResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return Embeddings{}, fmt.Errorf("%w: the answer is not JSON", ErrUnavailable)
	}

	vectors, err := orderVectors(resp, len(texts))
	if err != nil {
		return Embeddings{}, err
	}

	return Embeddings{Vectors: vectors, Usage: Usage{InputTokens: max(resp.Usage.PromptTokens, 0)}}, nil
}

// checkTexts refuses a call that the provider would refuse anyway.
func checkTexts(texts []string) error {
	if len(texts) == 0 || len(texts) > MaxEmbedTexts {
		return fmt.Errorf("%w: from 1 to %d texts per call", ErrRejected, MaxEmbedTexts)
	}
	if slices.ContainsFunc(texts, func(t string) bool { return strings.TrimSpace(t) == "" }) {
		return fmt.Errorf("%w: a text is empty", ErrRejected)
	}

	return nil
}

// orderVectors puts each vector at the place its index says, and checks that
// there is exactly one good vector per text.
func orderVectors(resp embeddingResponse, n int) ([][]float32, error) {
	if len(resp.Data) != n {
		return nil, fmt.Errorf("%w: wrong number of vectors", ErrInvalidResult)
	}

	vectors := make([][]float32, n)
	for _, d := range resp.Data {
		if d.Index < 0 || d.Index >= n || vectors[d.Index] != nil {
			return nil, fmt.Errorf("%w: wrong index", ErrInvalidResult)
		}
		// All zeros has no direction: every distance to it would be NaN.
		if len(d.Embedding) != store.EmbeddingDims || !slices.ContainsFunc(d.Embedding, func(v float32) bool { return v != 0 }) {
			return nil, fmt.Errorf("%w: a vector is not usable", ErrInvalidResult)
		}
		vectors[d.Index] = d.Embedding
	}

	return vectors, nil
}

// OpenEmbedder builds the Embedder that the settings ask for, like Open.
func OpenEmbedder(cfg Config) (Embedder, error) {
	switch cfg.Provider {
	case ProviderFake, "":
		return NewFakeEmbedder(), nil
	case ProviderOpenAI:
		return NewOpenAIEmbedder(cfg)
	default:
		return nil, fmt.Errorf("analyze: unknown provider %q", cfg.Provider)
	}
}
