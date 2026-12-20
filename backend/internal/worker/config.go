package worker

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Limits of the settings. Outside them a value is a typo, not a choice.
const (
	defaultConcurrency  = 2
	maxConcurrency      = 32
	defaultPollInterval = 2 * time.Second
	minPollInterval     = 100 * time.Millisecond
	maxPollInterval     = time.Minute
	maxPDFMemoryMB      = 2048
)

// Config holds the worker settings that come from environment variables.
type Config struct {
	// Concurrency is how many jobs run at the same time.
	Concurrency int

	// PollInterval is how long a worker waits before looking at the queue
	// again, when the queue is empty.
	PollInterval time.Duration

	// Embedded runs the worker inside the API process (WORKER_EMBEDDED). It is
	// how the free Render plan works: one service, so one process.
	Embedded bool

	// PDFMemoryMB caps the memory of one pdftotext run, in MiB. 0 means no cap
	// (the default, because the tool that sets the cap only exists on Linux).
	PDFMemoryMB int
}

// LoadConfig reads and validates the settings. getenv is os.Getenv in
// production and a fake in tests. A wrong value is an error, so the program
// refuses to start instead of running with a setting nobody intended.
func LoadConfig(getenv func(string) string) (Config, error) {
	var (
		cfg Config
		err error
	)

	if cfg.Concurrency, err = parseConcurrency(getenv("WORKER_CONCURRENCY")); err != nil {
		return Config{}, fmt.Errorf("WORKER_CONCURRENCY: %w", err)
	}

	if cfg.PollInterval, err = parsePollInterval(getenv("WORKER_POLL_INTERVAL")); err != nil {
		return Config{}, fmt.Errorf("WORKER_POLL_INTERVAL: %w", err)
	}

	if cfg.Embedded, err = parseBool(getenv("WORKER_EMBEDDED")); err != nil {
		return Config{}, fmt.Errorf("WORKER_EMBEDDED: %w", err)
	}

	if cfg.PDFMemoryMB, err = parsePDFMemory(getenv("WORKER_PDF_MEMORY_MB")); err != nil {
		return Config{}, fmt.Errorf("WORKER_PDF_MEMORY_MB: %w", err)
	}

	return cfg, nil
}

// parseBool accepts only "true" or "false". Empty means false.
func parseBool(value string) (bool, error) {
	switch strings.TrimSpace(value) {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, fmt.Errorf("must be true or false (got %q)", value)
	}
}

// parsePDFMemory accepts a whole number of MiB from 0 to maxPDFMemoryMB. Empty
// means 0, which is no limit.
func parsePDFMemory(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}

	n, err := strconv.Atoi(value)
	if err != nil || n < 0 || n > maxPDFMemoryMB {
		return 0, fmt.Errorf("must be a whole number of MiB from 0 to %d (got %q)", maxPDFMemoryMB, value)
	}

	return n, nil
}

// parseConcurrency accepts a whole number from 1 to maxConcurrency. Empty means
// the default.
func parseConcurrency(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultConcurrency, nil
	}

	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > maxConcurrency {
		return 0, fmt.Errorf("must be a whole number from 1 to %d (got %q)", maxConcurrency, value)
	}

	return n, nil
}

// parsePollInterval accepts a duration with a unit ("500ms", "2s") between
// minPollInterval and maxPollInterval. Empty means the default.
func parsePollInterval(value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultPollInterval, nil
	}

	d, err := time.ParseDuration(value)
	if err != nil || d < minPollInterval || d > maxPollInterval {
		return 0, fmt.Errorf("must be a duration with a unit, from %s to %s, like \"2s\" (got %q)",
			minPollInterval, maxPollInterval, value)
	}

	return d, nil
}
