package analyze

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What can go wrong with the provider. The worker acts differently on each, so
// they are different errors. None of them holds the key, the text of the
// document, or anything the provider wrote: only a fixed message and a status.
var (
	// ErrUnavailable means the provider could not answer now: too many requests
	// (429), a server error (5xx), a timeout, no network, or an answer we could
	// not read. Trying again later may work.
	ErrUnavailable = errors.New("analyze: the provider is not available")

	// ErrConfig means the provider refused our credentials or does not know the
	// model or the address (401, 403, 404). It is a setup problem, not a problem
	// of the document: the person who runs the system must fix it. Trying again
	// later works once they do.
	ErrConfig = errors.New("analyze: the provider refused the key, the model or the address")

	// ErrRejected means the provider refused this request itself (400, 413,
	// 422). The same request will be refused again, so trying again is useless.
	ErrRejected = errors.New("analyze: the provider rejected the request")
)

const (
	// maxAnswerTokens caps the answer, so it also caps the cost. Our answer is a
	// small JSON: the cap is generous, and an answer that hits it is refused.
	maxAnswerTokens = 1500

	// maxResponseBytes is the most we read from the provider.
	maxResponseBytes = 1 << 20
)

// OpenAI is an Extractor that asks the OpenAI chat completions API for a JSON
// answer that follows our schema (Structured Outputs). It uses net/http and no
// SDK, so there is no new dependency and every byte of the request is visible.
type OpenAI struct {
	apiKey        string
	model         string
	endpoint      string
	maxInputChars int
	client        *http.Client
}

// NewOpenAI builds the client. It checks only that nothing is missing: LoadConfig
// is where the values are checked in detail.
func NewOpenAI(cfg Config) (*OpenAI, error) {
	switch {
	case cfg.OpenAIKey == "":
		return nil, errors.New("analyze: the OpenAI key is empty")
	case cfg.Model == "":
		return nil, errors.New("analyze: the OpenAI model is empty")
	case cfg.BaseURL == "":
		return nil, errors.New("analyze: the OpenAI base URL is empty")
	case cfg.Timeout <= 0:
		return nil, errors.New("analyze: the timeout must be positive")
	case cfg.MaxInputChars <= 0:
		return nil, errors.New("analyze: the input limit must be positive")
	}

	return &OpenAI{
		apiKey:        cfg.OpenAIKey,
		model:         cfg.Model,
		endpoint:      strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions",
		maxInputChars: cfg.MaxInputChars,
		client: &http.Client{
			Timeout: cfg.Timeout,
			// Never follow a redirect: it could send the key and the document to
			// another host. A redirect is treated like any other unexpected status.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// The shapes of the request and of the answer. Only the fields we use.
type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model               string         `json:"model"`
	Messages            []chatMessage  `json:"messages"`
	ResponseFormat      responseFormat `json:"response_format"`
	MaxCompletionTokens int            `json:"max_completion_tokens"`
	Store               bool           `json:"store"`
}

type responseFormat struct {
	Type       string     `json:"type"`
	JSONSchema jsonSchema `json:"json_schema"`
}

type jsonSchema struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content *string `json:"content"`
			Refusal *string `json:"refusal"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
}

// Extract sends the document and returns the checked answer. The error tells
// what kind of failure it was: ErrInvalidResult (the answer is not acceptable),
// ErrRejected, ErrConfig or ErrUnavailable. If ctx ended, the error wraps
// ctx.Err() and none of those.
func (o *OpenAI) Extract(ctx context.Context, text string) (Output, error) {
	payload, err := json.Marshal(chatRequest{
		Model:    o.model,
		Messages: toChat(BuildMessages(text, o.maxInputChars)),
		ResponseFormat: responseFormat{
			Type:       "json_schema",
			JSONSchema: jsonSchema{Name: SchemaName, Strict: true, Schema: Schema()},
		},
		MaxCompletionTokens: maxAnswerTokens,
		// Ask the provider not to keep a copy of the document.
		Store: false,
	})
	if err != nil {
		return Output{}, fmt.Errorf("analyze: build the request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.endpoint, bytes.NewReader(payload))
	if err != nil {
		return Output{}, fmt.Errorf("analyze: build the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+o.apiKey)

	resp, err := o.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Output{}, fmt.Errorf("analyze: the call was stopped: %w", ctx.Err())
		}
		// The transport error names the address and the cause (refused, timeout).
		// It never holds the key (a header) or the document (the body).
		return Output{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return Output{}, statusError(resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return Output{}, fmt.Errorf("analyze: the call was stopped: %w", ctx.Err())
		}

		return Output{}, fmt.Errorf("%w: the answer could not be read", ErrUnavailable)
	}
	if len(body) > maxResponseBytes {
		return Output{}, fmt.Errorf("%w: the answer is too big", ErrUnavailable)
	}

	return o.output(body)
}

// output turns the body of a 200 answer into an Output.
func (o *OpenAI) output(body []byte) (Output, error) {
	var resp chatResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return Output{}, fmt.Errorf("%w: the answer is not JSON", ErrUnavailable)
	}

	if len(resp.Choices) == 0 {
		return Output{}, fmt.Errorf("%w: the provider gave no answer", ErrInvalidResult)
	}
	choice := resp.Choices[0]

	// The model may refuse (for example for a safety reason). What it says is
	// not kept: it could echo the document.
	if choice.Message.Refusal != nil && *choice.Message.Refusal != "" {
		return Output{}, fmt.Errorf("%w: the model refused to answer", ErrInvalidResult)
	}
	// "stop" is a finished answer. "length" is one cut by the token limit, and
	// "content_filter" one blocked by the provider: both are incomplete.
	if choice.FinishReason != "stop" {
		return Output{}, fmt.Errorf("%w: the answer is not complete (%s)", ErrInvalidResult, safeWord(choice.FinishReason))
	}

	var content string
	if choice.Message.Content != nil {
		content = *choice.Message.Content
	}

	result, err := Parse([]byte(content))
	if err != nil {
		return Output{}, err
	}

	return Output{
		Result: result,
		Raw:    []byte(content),
		Usage:  Usage{InputTokens: max(resp.Usage.PromptTokens, 0), OutputTokens: max(resp.Usage.CompletionTokens, 0)},
		Model:  o.modelName(resp.Model),
	}, nil
}

// modelName is the model the provider says it used (it adds a date, such as
// "gpt-4o-mini-2024-07-18"), or ours if that is missing or not believable. The
// database accepts 1 to 100 characters.
func (o *OpenAI) modelName(reported string) string {
	reported = strings.TrimSpace(reported)

	if reported == "" || len(reported) > maxModelChars || !utf8.ValidString(reported) ||
		strings.ContainsFunc(reported, unicode.IsControl) {
		return o.model
	}

	return reported
}

// statusError sorts an HTTP status into the kind of failure. Only the number
// goes in the message: the body of an error may echo what we sent.
func statusError(status int) error {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w (status %d)", ErrRejected, status)
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return fmt.Errorf("%w (status %d)", ErrConfig, status)
	default:
		// 429, 5xx, and anything we did not expect (a redirect, a proxy page).
		return fmt.Errorf("%w (status %d)", ErrUnavailable, status)
	}
}

func toChat(messages []Message) []chatMessage {
	out := make([]chatMessage, len(messages))
	for i, m := range messages {
		out[i] = chatMessage(m)
	}

	return out
}

// safeWord keeps a short word of letters and underscores (a finish reason), so
// that nothing odd from the provider reaches an error message.
func safeWord(s string) string {
	if len(s) == 0 || len(s) > 30 || strings.ContainsFunc(s, func(r rune) bool {
		return r != '_' && !unicode.IsLetter(r)
	}) {
		return "unknown"
	}

	return s
}
