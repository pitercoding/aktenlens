package analyze_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
)

// env turns a map into the getenv function that LoadConfig takes.
func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func openAIEnv(extra map[string]string) map[string]string {
	values := map[string]string{
		"LLM_PROVIDER":   "openai",
		"OPENAI_API_KEY": "sk-secret-key-123",
		"OPENAI_MODEL":   "gpt-4o-mini",
	}
	for k, v := range extra {
		values[k] = v
	}

	return values
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := analyze.LoadConfig(env(nil))
	if err != nil {
		t.Fatalf("expected an empty environment to work, got %v", err)
	}

	// With nothing set the system runs with the Fake: no key, no cost.
	if cfg.Provider != analyze.ProviderFake {
		t.Fatalf("expected the fake provider by default, got %q", cfg.Provider)
	}
	if cfg.Timeout != 60*time.Second || cfg.MaxInputChars != 60000 || cfg.DailyCallLimit != 20 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadConfigOpenAI(t *testing.T) {
	cfg, err := analyze.LoadConfig(env(openAIEnv(map[string]string{
		"OPENAI_BASE_URL":      "https://example.test/v1/",
		"LLM_TIMEOUT":          "30s",
		"LLM_MAX_INPUT_CHARS":  "20000",
		"LLM_DAILY_CALL_LIMIT": "5",
	})))
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if cfg.Provider != analyze.ProviderOpenAI || cfg.OpenAIKey != "sk-secret-key-123" ||
		cfg.Model != "gpt-4o-mini" || cfg.BaseURL != "https://example.test/v1" ||
		cfg.Timeout != 30*time.Second || cfg.MaxInputChars != 20000 || cfg.DailyCallLimit != 5 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadConfigOpenAIDefaultURL(t *testing.T) {
	cfg, err := analyze.LoadConfig(env(openAIEnv(nil)))
	if err != nil || cfg.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("expected the default URL, got %q (err %v)", cfg.BaseURL, err)
	}
}

func TestLoadConfigProviderIsNotCaseSensitive(t *testing.T) {
	cfg, err := analyze.LoadConfig(env(openAIEnv(map[string]string{"LLM_PROVIDER": " OpenAI "})))
	if err != nil || cfg.Provider != analyze.ProviderOpenAI {
		t.Fatalf("expected openai, got %q (err %v)", cfg.Provider, err)
	}
}

// A limit of zero means "no AI calls for any tenant". It is a choice, so it is
// allowed.
func TestLoadConfigAllowsAZeroDailyLimit(t *testing.T) {
	cfg, err := analyze.LoadConfig(env(map[string]string{"LLM_DAILY_CALL_LIMIT": "0"}))
	if err != nil || cfg.DailyCallLimit != 0 {
		t.Fatalf("expected a limit of 0, got %d (err %v)", cfg.DailyCallLimit, err)
	}
}

// A local test server uses plain http. Only a loopback address may do that.
func TestLoadConfigAllowsHTTPOnlyOnLoopback(t *testing.T) {
	for _, url := range []string{"http://127.0.0.1:8080/v1", "http://localhost:9000", "http://[::1]:9000"} {
		if _, err := analyze.LoadConfig(env(openAIEnv(map[string]string{"OPENAI_BASE_URL": url}))); err != nil {
			t.Errorf("%s must be accepted: %v", url, err)
		}
	}
}

func TestLoadConfigRefusesBadValues(t *testing.T) {
	tests := []struct {
		name     string
		values   map[string]string
		wantName string // the variable the message must name
	}{
		{"unknown provider", map[string]string{"LLM_PROVIDER": "gemini"}, "LLM_PROVIDER"},
		{"missing key", openAIEnv(map[string]string{"OPENAI_API_KEY": ""}), "OPENAI_API_KEY"},
		{"key of spaces", openAIEnv(map[string]string{"OPENAI_API_KEY": "   "}), "OPENAI_API_KEY"},
		{"missing model", openAIEnv(map[string]string{"OPENAI_MODEL": ""}), "OPENAI_MODEL"},
		{"model with a space", openAIEnv(map[string]string{"OPENAI_MODEL": "gpt 4"}), "OPENAI_MODEL"},
		{"model too long", openAIEnv(map[string]string{"OPENAI_MODEL": strings.Repeat("m", 101)}), "OPENAI_MODEL"},
		{"http to a real host", openAIEnv(map[string]string{"OPENAI_BASE_URL": "http://api.example.com/v1"}), "OPENAI_BASE_URL"},
		{"not a URL", openAIEnv(map[string]string{"OPENAI_BASE_URL": "not a url"}), "OPENAI_BASE_URL"},
		{"another scheme", openAIEnv(map[string]string{"OPENAI_BASE_URL": "ftp://example.com"}), "OPENAI_BASE_URL"},
		{"a URL with a password", openAIEnv(map[string]string{"OPENAI_BASE_URL": "https://user:pass@example.com"}), "OPENAI_BASE_URL"}, //nolint:gosec // G101: a fake password, the test checks that such a URL is refused
		{"a URL with no host", openAIEnv(map[string]string{"OPENAI_BASE_URL": "https:///v1"}), "OPENAI_BASE_URL"},
		{"timeout without a unit", map[string]string{"LLM_TIMEOUT": "60"}, "LLM_TIMEOUT"},
		{"timeout too short", map[string]string{"LLM_TIMEOUT": "10ms"}, "LLM_TIMEOUT"},
		{"timeout too long", map[string]string{"LLM_TIMEOUT": "1h"}, "LLM_TIMEOUT"},
		{"input limit is text", map[string]string{"LLM_MAX_INPUT_CHARS": "lots"}, "LLM_MAX_INPUT_CHARS"},
		{"input limit too small", map[string]string{"LLM_MAX_INPUT_CHARS": "10"}, "LLM_MAX_INPUT_CHARS"},
		{"input limit too big", map[string]string{"LLM_MAX_INPUT_CHARS": "99999999"}, "LLM_MAX_INPUT_CHARS"},
		{"daily limit negative", map[string]string{"LLM_DAILY_CALL_LIMIT": "-1"}, "LLM_DAILY_CALL_LIMIT"},
		{"daily limit too big", map[string]string{"LLM_DAILY_CALL_LIMIT": "100001"}, "LLM_DAILY_CALL_LIMIT"},
		{"daily limit is text", map[string]string{"LLM_DAILY_CALL_LIMIT": "many"}, "LLM_DAILY_CALL_LIMIT"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := analyze.LoadConfig(env(tt.values))

			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.wantName) {
				t.Fatalf("the message must name %s, got %v", tt.wantName, err)
			}
			if strings.Contains(err.Error(), "sk-secret-key-123") {
				t.Fatalf("the message must never contain the key: %v", err)
			}
		})
	}
}

// Setting up the key for the fake provider is harmless, and a wrong value for a
// setting that is not used must not stop the program.
func TestLoadConfigIgnoresOpenAISettingsWhenFake(t *testing.T) {
	_, err := analyze.LoadConfig(env(map[string]string{
		"LLM_PROVIDER":    "fake",
		"OPENAI_MODEL":    "bad model name",
		"OPENAI_BASE_URL": "not a url",
	}))
	if err != nil {
		t.Fatalf("OPENAI_* must be ignored with the fake provider, got %v", err)
	}
}

func TestConfigNeverPrintsTheKey(t *testing.T) {
	cfg, err := analyze.LoadConfig(env(openAIEnv(nil)))
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	for _, out := range []string{fmt.Sprintf("%v", cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg), cfg.String()} {
		if strings.Contains(out, "sk-secret-key-123") {
			t.Fatalf("the key was printed: %s", out)
		}
	}
}

func TestOpenChoosesTheProvider(t *testing.T) {
	fakeCfg, _ := analyze.LoadConfig(env(nil))
	got, err := analyze.Open(fakeCfg)
	if err != nil {
		t.Fatalf("open fake: %v", err)
	}
	if _, ok := got.(*analyze.Fake); !ok {
		t.Fatalf("expected a *Fake, got %T", got)
	}

	openAICfg, _ := analyze.LoadConfig(env(openAIEnv(nil)))
	got, err = analyze.Open(openAICfg)
	if err != nil {
		t.Fatalf("open openai: %v", err)
	}
	if _, ok := got.(*analyze.OpenAI); !ok {
		t.Fatalf("expected a *OpenAI, got %T", got)
	}
}

// A hand-made Config (not from LoadConfig) must not slip past the checks.
func TestOpenRefusesAnIncompleteConfig(t *testing.T) {
	_, err := analyze.Open(analyze.Config{Provider: analyze.ProviderOpenAI})

	if err == nil {
		t.Fatal("expected an error for an OpenAI config with no key and no model")
	}
}
