package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
	"github.com/pitercoding/aktenlens/backend/internal/document"
	"github.com/pitercoding/aktenlens/backend/internal/extract"
	"github.com/pitercoding/aktenlens/backend/internal/platform/testdb"
	"github.com/pitercoding/aktenlens/backend/internal/storage"
	"github.com/pitercoding/aktenlens/backend/internal/store"
	"github.com/pitercoding/aktenlens/backend/internal/worker"
)

// startServe runs serve in the background on a free port.
func startServe(t *testing.T, ctx context.Context, pool *worker.Pool) (url string, done <-chan error) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	srv := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
	}

	finished := make(chan error, 1)
	go func() { finished <- serve(ctx, srv, ln, pool) }()

	return "http://" + ln.Addr().String(), finished
}

func waitFor(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not return")
		return nil
	}
}

// Without a worker (nil), serve is just the HTTP server.
func TestServeWithoutWorker(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	url, done := startServe(t, ctx, nil)

	resp, err := http.Get(url) //nolint:gosec // G107: the URL is a local test server
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	_ = resp.Body.Close()

	cancel()
	if err := waitFor(t, done); err != nil {
		t.Fatalf("expected a clean stop, got %v", err)
	}
}

// With a worker, the same process serves requests AND processes jobs, and one
// stop signal stops both.
func TestServeRunsTheWorkerAndStopsIt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	db := testdb.NewPool(t)
	q := store.New(db)
	files := storage.NewMemory()

	tenant, err := q.CreateTenant(ctx, "Acme GmbH")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	user, err := q.CreateUser(ctx, store.CreateUserParams{Email: "alice@example.com", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	doc, err := document.NewService(db, files).Upload(ctx, document.UploadInput{
		TenantID: tenant.ID, UserID: user.ID, Filename: "contract.pdf",
		Content: strings.NewReader("%PDF-1.4 fictional contract"),
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	budget, err := analyze.NewBudget(db, 20)
	if err != nil {
		t.Fatalf("new budget: %v", err)
	}

	pool, err := worker.New(worker.Config{Concurrency: 1, PollInterval: 10 * time.Millisecond},
		db, files, &extract.Fake{Text: "hello"}, analyze.NewFake(), analyze.NewFakeEmbedder(), budget)
	if err != nil {
		t.Fatalf("new worker: %v", err)
	}

	_, done := startServe(t, ctx, pool)

	deadline := time.Now().Add(10 * time.Second)
	for {
		got, err := q.GetDocument(ctx, store.GetDocumentParams{TenantID: tenant.ID, ID: doc.ID})
		if err != nil {
			t.Fatalf("get document: %v", err)
		}
		if got.Status == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the embedded worker never processed the document (status %q)", got.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	if err := waitFor(t, done); err != nil {
		t.Fatalf("expected a clean stop, got %v", err)
	}
}

// If the HTTP server dies by itself, the worker must not be left running alone
// as a zombie: serve stops it and returns the error.
func TestServeStopsTheWorkerWhenTheServerFails(t *testing.T) {
	db := testdb.NewPool(t)

	budget, err := analyze.NewBudget(db, 20)
	if err != nil {
		t.Fatalf("new budget: %v", err)
	}

	pool, err := worker.New(worker.Config{Concurrency: 1, PollInterval: 10 * time.Millisecond},
		db, storage.NewMemory(), &extract.Fake{}, analyze.NewFake(), analyze.NewFakeEmbedder(), budget)
	if err != nil {
		t.Fatalf("new worker: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	_ = ln.Close() // Serve fails right away: the listener is closed.

	done := make(chan error, 1)
	go func() { done <- serve(context.Background(), &http.Server{ReadHeaderTimeout: time.Second}, ln, pool) }()

	if err := waitFor(t, done); err == nil {
		t.Fatal("expected the serve error")
	}
}

// WORKER_EMBEDDED=true with documents disabled (no storage) is a configuration
// mistake: the program must refuse to start, not run a worker that fails every job.
func TestNewEmbeddedWorkerNeedsStorage(t *testing.T) {
	db := testdb.NewPool(t)

	llm := analyze.Config{Provider: analyze.ProviderFake, DailyCallLimit: 5}

	if _, err := newEmbeddedWorker(worker.Config{Concurrency: 1, PollInterval: time.Second}, llm, db, nil); err == nil {
		t.Fatal("expected an error")
	}
}

// An AI setting that cannot work (OpenAI with no key) must stop the program at
// startup, not make every analyze job fail later. It is noticed before the PDF
// tool is looked for, so this test does not depend on poppler being installed.
func TestNewEmbeddedWorkerNeedsAWorkingAISetting(t *testing.T) {
	db := testdb.NewPool(t)
	llm := analyze.Config{Provider: analyze.ProviderOpenAI}

	_, err := newEmbeddedWorker(worker.Config{Concurrency: 1, PollInterval: time.Second}, llm, db, storage.NewMemory())

	if err == nil || errors.Is(err, extract.ErrToolNotFound) {
		t.Fatalf("expected an AI setting error, got %v", err)
	}
}
