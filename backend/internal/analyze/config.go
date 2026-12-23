package analyze

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The providers we can use.
const (
	// ProviderFake answers with a fixed contract and never leaves the process.
	// It is the default: with no settings, the system works and costs nothing.
	ProviderFake   = "fake"
	ProviderOpenAI = "openai"
)

// Limits of the settings. Outside them a value is a typo, not a choice.
const (
	defaultBaseURL        = "https://api.openai.com/v1"
	defaultTimeout        = 60 * time.Second
	minTimeout            = time.Second
	maxTimeout            = 5 * time.Minute
	defaultMaxInputChars  = DefaultMaxInputChars
	minMaxInputChars      = 1000
	maxMaxInputChars      = 500000
	defaultDailyCallLimit = 20
	defaultDailyAskLimit  = 20
	maxDailyCallLimit     = 100000
	maxModelChars         = 100
	// Its vectors have store.EmbeddingDims numbers.
	defaultEmbeddingModel = "text-embedding-3-small"
)

var modelName = regexp.MustCompile(`^[A-Za-z0-9._:/-]+$`)

// Config holds the AI settings that come from environment variables.
type Config struct {
	// Provider is ProviderFake or ProviderOpenAI.
	Provider string

	// The OpenAI settings. They are checked only when Provider is "openai".
	// OpenAIKey is a secret: it is never printed (see String) and never put in
	// an error message.
	OpenAIKey string
	Model     string
	BaseURL   string
	// EmbeddingModel makes the vectors of the search.
	EmbeddingModel string

	// Timeout is how long one call to the provider may take.
	Timeout time.Duration

	// MaxInputChars is how much of a document is sent to the provider. Less
	// text means a cheaper call.
	MaxInputChars int

	// DailyCallLimit is how many calls each tenant may make per day. 0 means
	// none: the AI is off.
	DailyCallLimit int

	// DailyAskLimit is how many questions each tenant may ask per day.
	DailyAskLimit int
}

// String lists the settings without the key, so a Config that is printed or
// logged by mistake does not leak it.
func (c Config) String() string {
	key := "not set"
	if c.OpenAIKey != "" {
		key = "set"
	}

	return fmt.Sprintf("analyze.Config{Provider:%s Model:%s EmbeddingModel:%s BaseURL:%s OpenAIKey:%s Timeout:%s MaxInputChars:%d DailyCallLimit:%d DailyAskLimit:%d}",
		c.Provider, c.Model, c.EmbeddingModel, c.BaseURL, key, c.Timeout, c.MaxInputChars, c.DailyCallLimit, c.DailyAskLimit)
}

// GoString makes %#v safe too (fmt does not use String for it).
func (c Config) GoString() string { return c.String() }

// LoadConfig reads and validates the settings. getenv is os.Getenv in
// production and a fake in tests. A wrong value is an error, so the program
// refuses to start instead of running with a setting nobody intended.
func LoadConfig(getenv func(string) string) (Config, error) {
	var (
		cfg Config
		err error
	)

	if cfg.Provider, err = parseProvider(getenv("LLM_PROVIDER")); err != nil {
		return Config{}, fmt.Errorf("LLM_PROVIDER: %w", err)
	}

	if cfg.Timeout, err = parseTimeout(getenv("LLM_TIMEOUT")); err != nil {
		return Config{}, fmt.Errorf("LLM_TIMEOUT: %w", err)
	}

	if cfg.MaxInputChars, err = parseInt(getenv("LLM_MAX_INPUT_CHARS"), defaultMaxInputChars, minMaxInputChars, maxMaxInputChars); err != nil {
		return Config{}, fmt.Errorf("LLM_MAX_INPUT_CHARS: %w", err)
	}

	if cfg.DailyCallLimit, err = parseInt(getenv("LLM_DAILY_CALL_LIMIT"), defaultDailyCallLimit, 0, maxDailyCallLimit); err != nil {
		return Config{}, fmt.Errorf("LLM_DAILY_CALL_LIMIT: %w", err)
	}

	if cfg.DailyAskLimit, err = parseInt(getenv("LLM_DAILY_ASK_LIMIT"), defaultDailyAskLimit, 0, maxDailyCallLimit); err != nil {
		return Config{}, fmt.Errorf("LLM_DAILY_ASK_LIMIT: %w", err)
	}

	if cfg.Provider != ProviderOpenAI {
		return cfg, nil
	}

	// Only the variable names go in the messages, never the values.
	cfg.OpenAIKey = strings.TrimSpace(getenv("OPENAI_API_KEY"))
	if cfg.OpenAIKey == "" {
		return Config{}, fmt.Errorf("OPENAI_API_KEY: is required when LLM_PROVIDER=openai")
	}
	if strings.ContainsFunc(cfg.OpenAIKey, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return Config{}, fmt.Errorf("OPENAI_API_KEY: must not contain spaces or control characters")
	}

	cfg.Model = strings.TrimSpace(getenv("OPENAI_MODEL"))
	if cfg.Model == "" {
		return Config{}, fmt.Errorf("OPENAI_MODEL: is required when LLM_PROVIDER=openai")
	}
	if len(cfg.Model) > maxModelChars || !modelName.MatchString(cfg.Model) {
		return Config{}, fmt.Errorf("OPENAI_MODEL: must be a model name of at most %d characters (letters, digits and . _ : / -)", maxModelChars)
	}

	cfg.EmbeddingModel = strings.TrimSpace(getenv("OPENAI_EMBEDDING_MODEL"))
	if cfg.EmbeddingModel == "" {
		cfg.EmbeddingModel = defaultEmbeddingModel
	}
	if len(cfg.EmbeddingModel) > maxModelChars || !modelName.MatchString(cfg.EmbeddingModel) {
		return Config{}, fmt.Errorf("OPENAI_EMBEDDING_MODEL: must be a model name of at most %d characters (letters, digits and . _ : / -)", maxModelChars)
	}

	if cfg.BaseURL, err = parseBaseURL(getenv("OPENAI_BASE_URL")); err != nil {
		return Config{}, fmt.Errorf("OPENAI_BASE_URL: %w", err)
	}

	return cfg, nil
}

// parseProvider accepts "" (the fake), "fake" or "openai", any case. Anything
// else is an error: a typo must not silently turn the AI into the fake.
func parseProvider(value string) (string, error) {
	switch p := strings.ToLower(strings.TrimSpace(value)); p {
	case "", ProviderFake:
		return ProviderFake, nil
	case ProviderOpenAI:
		return p, nil
	default:
		return "", fmt.Errorf("unknown provider %q (use \"fake\" or \"openai\")", value)
	}
}

// parseBaseURL accepts an https URL with no password. Plain http is accepted
// only for the own machine (tests, a local gateway): the key and the documents
// must never cross a network without TLS. Empty means the OpenAI address.
func parseBaseURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultBaseURL, nil
	}

	u, err := url.Parse(value)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("must be an https URL with a host, like %q", defaultBaseURL)
	}

	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && isLoopback(u.Hostname()):
	default:
		return "", fmt.Errorf("must use https (http is only accepted for localhost)")
	}

	return strings.TrimRight(value, "/"), nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// parseTimeout accepts a duration with a unit ("60s") between minTimeout and
// maxTimeout. Empty means the default.
func parseTimeout(value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultTimeout, nil
	}

	d, err := time.ParseDuration(value)
	if err != nil || d < minTimeout || d > maxTimeout {
		return 0, fmt.Errorf("must be a duration with a unit, from %s to %s, like \"60s\" (got %q)", minTimeout, maxTimeout, value)
	}

	return d, nil
}

// parseInt accepts a whole number from min to max. Empty means the default.
func parseInt(value string, def, min, max int) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return def, nil
	}

	n, err := strconv.Atoi(value)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("must be a whole number from %d to %d (got %q)", min, max, value)
	}

	return n, nil
}

// Open builds the Extractor that the settings ask for. Like storage.Open, the
// API and the worker both call it, so they use the same code.
func Open(cfg Config) (Extractor, error) {
	switch cfg.Provider {
	case ProviderFake, "":
		return NewFake(), nil
	case ProviderOpenAI:
		return NewOpenAI(cfg)
	default:
		return nil, fmt.Errorf("analyze: unknown provider %q", cfg.Provider)
	}
}
