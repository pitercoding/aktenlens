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
)

// apiClient does the HTTP of every call to OpenAI, so all of them have the same
// protections: a timeout, no redirects, a limit on the answer and errors that
// never hold the key or what we sent.
type apiClient struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

// newAPIClient checks only that nothing is missing: LoadConfig is where the
// values are checked in detail.
func newAPIClient(cfg Config) (apiClient, error) {
	switch {
	case cfg.OpenAIKey == "":
		return apiClient{}, errors.New("analyze: the OpenAI key is empty")
	case cfg.BaseURL == "":
		return apiClient{}, errors.New("analyze: the OpenAI base URL is empty")
	case cfg.Timeout <= 0:
		return apiClient{}, errors.New("analyze: the timeout must be positive")
	}

	return apiClient{
		apiKey:  cfg.OpenAIKey,
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		client: &http.Client{
			Timeout: cfg.Timeout,
			// Never follow a redirect: it could send the key and the document to
			// another host. A redirect is treated like any other unexpected status.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// post sends body as JSON to path and returns the body of a 200 answer, of at
// most maxBytes. The error is ErrRejected, ErrConfig or ErrUnavailable; if ctx
// ended, it wraps ctx.Err() and none of those.
func (a apiClient) post(ctx context.Context, path string, body any, maxBytes int64) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("analyze: build the request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("analyze: build the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.apiKey)

	resp, err := a.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("analyze: the call was stopped: %w", ctx.Err())
		}
		// The transport error names the address and the cause (refused, timeout).
		// It never holds the key (a header) or the document (the body).
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode)
	}

	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("analyze: the call was stopped: %w", ctx.Err())
		}

		return nil, fmt.Errorf("%w: the answer could not be read", ErrUnavailable)
	}
	if int64(len(answer)) > maxBytes {
		return nil, fmt.Errorf("%w: the answer is too big", ErrUnavailable)
	}

	return answer, nil
}
