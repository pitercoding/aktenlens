// Package analyze turns the text of a document into structured fields, with
// the help of a language model (an LLM).
//
// The most important rule of this package: the model is not trusted. The text
// of the document is untrusted (it may try to give orders to the model), and so
// is the answer (the model may be fooled, or just wrong). So the answer is only
// accepted after Parse checks every field, and it is only ever stored as data:
// it is never run, never used to build a query and never obeyed.
//
// This file has the types. Parse (validate.go) checks an answer, Schema
// (schema.go) tells the model what shape to answer in, BuildMessages
// (prompt.go) builds the request, and Fake (fake.go) is the stand-in for tests.
package analyze

import (
	"context"
	"errors"
)

// The kinds of document. They match the CHECK in migration 00007 and the enum
// in the schema (a test checks the schema).
const (
	DocContract   = "contract"
	DocInvoice    = "invoice"
	DocEmployment = "employment"
	DocInsurance  = "insurance"
	DocReport     = "report"
	DocOther      = "other"
)

// DocTypes lists every kind of document the model may answer with.
var DocTypes = []string{DocContract, DocInvoice, DocEmployment, DocInsurance, DocReport, DocOther}

// Limits of an answer. Outside them the answer is refused. Most of them are
// also a CHECK in the database (a second barrier).
const (
	MaxParties     = 20
	MaxPartyChars  = 200
	MaxNoticeDays  = 3650 // ten years
	MaxAmountCents = 1_000_000_000_000
	// MaxRawBytes is the size of the biggest answer we read. It matches the
	// CHECK on extractions.raw (migration 00007).
	MaxRawBytes = 65536
)

// ErrInvalidResult means the answer of the model is not acceptable. Asking
// again with the same text may give another answer, but we do not count on it:
// the worker treats this as a permanent failure. The message never repeats
// what the model wrote.
var ErrInvalidResult = errors.New("analyze: the answer of the model is not valid")

// Result is what we learn from a document. A field that the document does not
// say is nil (JSON null): the model is told to say "I do not know" and not to
// guess.
type Result struct {
	DocType string   `json:"doc_type"`
	Parties []string `json:"parties"`

	// AmountCents is the main amount in cents (12500.00 EUR is 1250000), and
	// Currency its ISO 4217 code. They come together or not at all.
	AmountCents *int64  `json:"amount_cents"`
	Currency    *string `json:"currency"`

	// The dates are "YYYY-MM-DD". StartTime and EndTime give them as time.Time.
	StartDate *string `json:"start_date"`
	EndDate   *string `json:"end_date"`

	NoticePeriodDays *int `json:"notice_period_days"`
}

// Usage is what the call cost, as reported by the provider.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
}

// Output is everything one call gives back.
type Output struct {
	// Result is the checked answer.
	Result Result
	// Raw is the answer exactly as the model wrote it (it passed Parse). It is
	// saved in extractions.raw.
	Raw []byte
	// Usage is the cost, to count against the daily limit.
	Usage Usage
	// Model is the name of the model that answered.
	Model string
}

// Extractor reads the text of a document and says what it found. It is an
// interface so that the worker is tested with a Fake and never calls a real
// provider in a test.
//
// An implementation must return an error that wraps ErrInvalidResult when the
// answer fails Parse, and must never put the text of the document in an error.
type Extractor interface {
	Extract(ctx context.Context, text string) (Output, error)
}
