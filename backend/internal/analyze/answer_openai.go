package analyze

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// answerSchema is the shape of the answer, for strict structured outputs.
var answerSchema = json.RawMessage(`{
	"type": "object",
	"additionalProperties": false,
	"required": ["answered", "answer", "sources"],
	"properties": {
		"answered": {"type": "boolean", "description": "False when the excerpts do not answer the question."},
		"answer": {"type": "string", "description": "The answer in plain text. Empty when not answered."},
		"sources": {"type": "array", "items": {"type": "integer"}, "description": "Numbers of the excerpts used."}
	}
}`)

// OpenAIAnswerer asks the OpenAI chat completions API.
type OpenAIAnswerer struct {
	api   apiClient
	model string
}

// NewOpenAIAnswerer builds the client. It uses the same model as the analysis.
func NewOpenAIAnswerer(cfg Config) (*OpenAIAnswerer, error) {
	if cfg.Model == "" {
		return nil, errors.New("analyze: the OpenAI model is empty")
	}
	api, err := newAPIClient(cfg)
	if err != nil {
		return nil, err
	}

	return &OpenAIAnswerer{api: api, model: cfg.Model}, nil
}

// Answer sends the question and the excerpts. The errors are the same as those
// of OpenAI.Extract, and never hold the question or the text.
func (o *OpenAIAnswerer) Answer(ctx context.Context, question string, excerpts []string) (AnswerOutput, error) {
	if err := checkAnswerInput(question, excerpts); err != nil {
		return AnswerOutput{}, err
	}

	body, err := o.api.post(ctx, "/chat/completions", chatRequest{
		Model:    o.model,
		Messages: toChat(BuildAnswerMessages(question, excerpts)),
		ResponseFormat: responseFormat{
			Type:       "json_schema",
			JSONSchema: jsonSchema{Name: "document_answer", Strict: true, Schema: answerSchema},
		},
		MaxCompletionTokens: maxAnswerTokens,
		Store:               false,
	}, maxResponseBytes)
	if err != nil {
		return AnswerOutput{}, err
	}

	reply, err := parseChat(body)
	if err != nil {
		return AnswerOutput{}, err
	}

	answer, err := ParseAnswer([]byte(reply.content), len(excerpts))
	if err != nil {
		return AnswerOutput{}, err
	}

	return AnswerOutput{Answer: answer, Usage: reply.usage, Model: o.model}, nil
}

// OpenAnswerer builds the Answerer that the settings ask for, like Open.
func OpenAnswerer(cfg Config) (Answerer, error) {
	switch cfg.Provider {
	case ProviderFake, "":
		return NewFakeAnswerer(), nil
	case ProviderOpenAI:
		return NewOpenAIAnswerer(cfg)
	default:
		return nil, fmt.Errorf("analyze: unknown provider %q", cfg.Provider)
	}
}
