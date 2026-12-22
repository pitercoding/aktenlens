package analyze_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
)

const (
	testKey      = "sk-test-key-123"
	documentText = "Rental contract between Acme GmbH and Beta AG. SECRET-SALARY-4200."
)

// completion builds the JSON of an answer of the chat completions API.
func completion(content string, mutate func(m map[string]any)) string {
	m := map[string]any{
		"model": "test-model-2026-01-01",
		"choices": []any{map[string]any{
			"finish_reason": "stop",
			"message":       map[string]any{"role": "assistant", "content": content, "refusal": nil},
		}},
		"usage": map[string]any{"prompt_tokens": 321, "completion_tokens": 45},
	}
	if mutate != nil {
		mutate(m)
	}

	raw, _ := json.Marshal(m)

	return string(raw)
}

// provider starts a fake provider and returns an OpenAI client that talks to
// it. handler decides what the provider answers.
func provider(t *testing.T, handler http.HandlerFunc, mutate func(c *analyze.Config)) *analyze.OpenAI {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	cfg := analyze.Config{
		Provider:       analyze.ProviderOpenAI,
		OpenAIKey:      testKey,
		Model:          "test-model",
		BaseURL:        srv.URL,
		Timeout:        2 * time.Second,
		MaxInputChars:  1000,
		DailyCallLimit: 20,
	}
	if mutate != nil {
		mutate(&cfg)
	}

	client, err := analyze.NewOpenAI(cfg)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	return client
}

// reply makes a handler that always answers with the given status and body.
func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func goodContent() string { return string(answer0()) }

func answer0() []byte {
	return []byte(`{"doc_type":"contract","parties":["Acme GmbH","Beta AG"],"amount_cents":1250000,` +
		`"currency":"EUR","start_date":"2026-01-01","end_date":"2026-12-31","notice_period_days":90}`)
}

func TestOpenAISendsTheRequestWeExpect(t *testing.T) {
	var (
		gotMethod, gotPath, gotAuth, gotType string
		gotBody                              map[string]any
	)

	client := provider(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		gotAuth, gotType = r.Header.Get("Authorization"), r.Header.Get("Content-Type")

		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("the request body is not JSON: %v", err)
		}

		reply(http.StatusOK, completion(goodContent(), nil))(w, r)
	}, nil)

	if _, err := client.Extract(context.Background(), documentText); err != nil {
		t.Fatalf("extract: %v", err)
	}

	if gotMethod != http.MethodPost || gotPath != "/chat/completions" {
		t.Fatalf("expected POST /chat/completions, got %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer "+testKey {
		t.Fatalf("the key must go in the Authorization header, got %q", gotAuth)
	}
	if !strings.HasPrefix(gotType, "application/json") {
		t.Fatalf("expected a JSON request, got %q", gotType)
	}

	if gotBody["model"] != "test-model" {
		t.Fatalf("expected the configured model, got %v", gotBody["model"])
	}
	// Do not let the provider keep a copy of the document.
	if gotBody["store"] != false {
		t.Fatalf(`expected "store": false, got %v`, gotBody["store"])
	}
	// A cap on the answer is a cap on the cost.
	if cap, _ := gotBody["max_completion_tokens"].(float64); cap <= 0 {
		t.Fatalf("expected a positive max_completion_tokens, got %v", gotBody["max_completion_tokens"])
	}

	format, _ := gotBody["response_format"].(map[string]any)
	spec, _ := format["json_schema"].(map[string]any)
	if format["type"] != "json_schema" || spec["strict"] != true || spec["name"] != analyze.SchemaName {
		t.Fatalf("expected a strict json_schema format, got %v", format)
	}
	sent, _ := json.Marshal(spec["schema"])
	if !jsonEqual(t, sent, analyze.Schema()) {
		t.Fatalf("the schema sent is not our schema: %s", sent)
	}
}

// The document is untrusted: it may only be in the user message.
func TestOpenAIPutsTheDocumentOnlyInTheUserMessage(t *testing.T) {
	var messages []struct{ Role, Content string }

	client := provider(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		messages = body.Messages

		reply(http.StatusOK, completion(goodContent(), nil))(w, r)
	}, nil)

	if _, err := client.Extract(context.Background(), documentText); err != nil {
		t.Fatalf("extract: %v", err)
	}

	if len(messages) != 2 || messages[0].Role != "system" || messages[1].Role != "user" {
		t.Fatalf("expected [system, user], got %+v", messages)
	}
	if strings.Contains(messages[0].Content, "SECRET-SALARY-4200") {
		t.Fatal("the document must not be in the system message")
	}
	if !strings.Contains(messages[1].Content, "<document>\n"+documentText+"\n</document>") {
		t.Fatalf("the user message must hold the wrapped document, got %q", messages[1].Content)
	}
}

func TestOpenAICutsALongDocument(t *testing.T) {
	var user string

	client := provider(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		user = body.Messages[1].Content

		reply(http.StatusOK, completion(goodContent(), nil))(w, r)
	}, func(c *analyze.Config) { c.MaxInputChars = 50 })

	if _, err := client.Extract(context.Background(), strings.Repeat("x", 500)); err != nil {
		t.Fatalf("extract: %v", err)
	}

	if n := strings.Count(user, "x"); n != 50 {
		t.Fatalf("expected 50 characters of the document, got %d", n)
	}
}

func TestOpenAIReturnsTheCheckedAnswer(t *testing.T) {
	client := provider(t, reply(http.StatusOK, completion(goodContent(), nil)), nil)

	out, err := client.Extract(context.Background(), documentText)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}

	if out.Result.DocType != analyze.DocContract || len(out.Result.Parties) != 2 ||
		out.Result.AmountCents == nil || *out.Result.AmountCents != 1250000 {
		t.Fatalf("unexpected result: %+v", out.Result)
	}
	if string(out.Raw) != goodContent() {
		t.Fatalf("raw must be the answer as the model wrote it, got %s", out.Raw)
	}
	if out.Usage.InputTokens != 321 || out.Usage.OutputTokens != 45 {
		t.Fatalf("unexpected usage: %+v", out.Usage)
	}
	if out.Model != "test-model-2026-01-01" {
		t.Fatalf("expected the model the provider reports, got %q", out.Model)
	}
}

func TestOpenAIUsesTheConfiguredModelWhenTheProviderSaysNone(t *testing.T) {
	body := completion(goodContent(), func(m map[string]any) { delete(m, "model") })
	client := provider(t, reply(http.StatusOK, body), nil)

	out, err := client.Extract(context.Background(), documentText)
	if err != nil || out.Model != "test-model" {
		t.Fatalf("expected the configured model, got %q (err %v)", out.Model, err)
	}
}

// The model name goes into extractions.model, which is 1 to 100 characters.
func TestOpenAIDoesNotTrustAnAbsurdModelName(t *testing.T) {
	body := completion(goodContent(), func(m map[string]any) { m["model"] = strings.Repeat("m", 500) })
	client := provider(t, reply(http.StatusOK, body), nil)

	out, err := client.Extract(context.Background(), documentText)
	if err != nil || out.Model != "test-model" {
		t.Fatalf("expected the configured model, got %q (err %v)", out.Model, err)
	}
}

func TestOpenAIAnswersThatAreNotAcceptable(t *testing.T) {
	extraField := strings.Replace(goodContent(), `"doc_type"`, `"is_admin":true,"doc_type"`, 1)

	tests := []struct {
		name string
		body string
	}{
		{"the model refused", completion("", func(m map[string]any) {
			msg := m["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
			msg["refusal"] = "I cannot help with that"
			msg["content"] = nil
		})},
		{"the answer was cut by the token limit", completion(`{"doc_type":"contr`, func(m map[string]any) {
			m["choices"].([]any)[0].(map[string]any)["finish_reason"] = "length"
		})},
		{"blocked by the content filter", completion("", func(m map[string]any) {
			m["choices"].([]any)[0].(map[string]any)["finish_reason"] = "content_filter"
		})},
		{"an answer with an extra field", completion(extraField, nil)},
		{"an answer that is not JSON", completion("Sure! Here is your data.", nil)},
		{"an empty answer", completion("", nil)},
		{"no choices", completion("", func(m map[string]any) { m["choices"] = []any{} })},
		{"an unknown document type", completion(strings.Replace(goodContent(), `"contract"`, `"hack"`, 1), nil)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := provider(t, reply(http.StatusOK, tt.body), nil)

			_, err := client.Extract(context.Background(), documentText)

			if !errors.Is(err, analyze.ErrInvalidResult) {
				t.Fatalf("expected ErrInvalidResult, got %v", err)
			}
		})
	}
}

// What the provider said is sorted into three kinds, because the worker acts
// differently on each: try again later, look at the setup, or never try again.
func TestOpenAIStatusCodes(t *testing.T) {
	tests := []struct {
		status int
		want   error
	}{
		{http.StatusBadRequest, analyze.ErrRejected},
		{http.StatusRequestEntityTooLarge, analyze.ErrRejected},
		{http.StatusUnprocessableEntity, analyze.ErrRejected},

		{http.StatusUnauthorized, analyze.ErrConfig},
		{http.StatusForbidden, analyze.ErrConfig},
		{http.StatusNotFound, analyze.ErrConfig},

		{http.StatusTooManyRequests, analyze.ErrUnavailable},
		{http.StatusInternalServerError, analyze.ErrUnavailable},
		{http.StatusBadGateway, analyze.ErrUnavailable},
		{http.StatusServiceUnavailable, analyze.ErrUnavailable},
		{http.StatusTeapot, analyze.ErrUnavailable},
		{http.StatusFound, analyze.ErrUnavailable},
	}

	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			client := provider(t, reply(tt.status, `{"error":{"message":"nope"}}`), nil)

			_, err := client.Extract(context.Background(), documentText)

			if !errors.Is(err, tt.want) {
				t.Fatalf("status %d: expected %v, got %v", tt.status, tt.want, err)
			}
			if errors.Is(err, analyze.ErrInvalidResult) && tt.want != analyze.ErrInvalidResult {
				t.Fatalf("status %d must not look like a bad answer: %v", tt.status, err)
			}
		})
	}
}

// The error ends in jobs.last_error and in the logs. It must hold neither the
// key, nor the document, nor anything the provider wrote.
func TestOpenAIErrorsNeverLeak(t *testing.T) {
	body := `{"error":{"message":"you sent: SECRET-SALARY-4200 with key ` + testKey + ` BODY-OF-PROVIDER"}}`

	for _, status := range []int{400, 401, 429, 500} {
		client := provider(t, reply(status, body), nil)

		_, err := client.Extract(context.Background(), documentText)
		if err == nil {
			t.Fatalf("status %d: expected an error", status)
		}

		for _, secret := range []string{testKey, "SECRET-SALARY-4200", "BODY-OF-PROVIDER", "Acme GmbH"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("status %d: the error leaks %q: %v", status, secret, err)
			}
		}
	}
}

func TestOpenAITimeout(t *testing.T) {
	client := provider(t, func(w http.ResponseWriter, r *http.Request) {
		// The server only notices a closed connection after the body was read.
		_, _ = io.Copy(io.Discard, r.Body)

		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}, func(c *analyze.Config) { c.Timeout = 50 * time.Millisecond })

	_, err := client.Extract(context.Background(), documentText)

	if !errors.Is(err, analyze.ErrUnavailable) {
		t.Fatalf("a slow provider is a reason to try again later, got %v", err)
	}
}

// When the worker shuts down, the context is cancelled. That is not the
// provider's fault, and the error must say so (the worker ignores it).
func TestOpenAICancelledContext(t *testing.T) {
	started := make(chan struct{})
	client := provider(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
	}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()

	_, err := client.Extract(ctx, documentText)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if errors.Is(err, analyze.ErrUnavailable) {
		t.Fatalf("a cancelled call is not an unavailable provider: %v", err)
	}
}

func TestOpenAIProviderDown(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nobody listens here anymore

	client, err := analyze.NewOpenAI(analyze.Config{
		OpenAIKey: testKey, Model: "m", BaseURL: url, Timeout: time.Second, MaxInputChars: 100,
	})
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Extract(context.Background(), "x")

	if !errors.Is(err, analyze.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

// A provider (or something pretending to be one) must not be able to fill our
// memory with an endless answer.
func TestOpenAIReadsOnlyALimitedAnswer(t *testing.T) {
	client := provider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"junk":"`)
		chunk := strings.Repeat("a", 1<<16)
		for range 64 { // 4 MiB
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
		}
	}, nil)

	_, err := client.Extract(context.Background(), documentText)

	if !errors.Is(err, analyze.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for an oversized answer, got %v", err)
	}
}

func TestOpenAIDoesNotFollowRedirects(t *testing.T) {
	hit := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	t.Cleanup(target.Close)

	client := provider(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}, nil)

	_, err := client.Extract(context.Background(), documentText)

	if hit {
		t.Fatal("the client followed a redirect: the key and the document could go to another host")
	}
	if !errors.Is(err, analyze.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func TestNewOpenAIRefusesAnIncompleteConfig(t *testing.T) {
	good := analyze.Config{OpenAIKey: "k", Model: "m", BaseURL: "https://example.test", Timeout: time.Second, MaxInputChars: 100}

	for name, mutate := range map[string]func(c *analyze.Config){
		"no key":      func(c *analyze.Config) { c.OpenAIKey = "" },
		"no model":    func(c *analyze.Config) { c.Model = "" },
		"no URL":      func(c *analyze.Config) { c.BaseURL = "" },
		"no timeout":  func(c *analyze.Config) { c.Timeout = 0 },
		"no max text": func(c *analyze.Config) { c.MaxInputChars = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := good
			mutate(&cfg)

			if _, err := analyze.NewOpenAI(cfg); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()

	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("not JSON: %v", err)
	}

	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)

	return string(xb) == string(yb)
}
