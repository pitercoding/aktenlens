package analyze

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const dateLayout = "2006-01-02"

// fieldNames are the keys an answer must have, no more and no less.
var fieldNames = []string{
	"doc_type", "parties", "amount_cents", "currency",
	"start_date", "end_date", "notice_period_days",
}

// invalid builds an ErrInvalidResult with a fixed reason. The reason names the
// problem, never the value: the model may have repeated part of a document.
func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidResult, fmt.Sprintf(format, args...))
}

// Parse checks the answer of the model and turns it into a Result. It refuses
// anything that is not exactly what the schema asks for: another shape, an
// unknown kind, a field out of range, a missing or extra field, or text after
// the answer. Every error wraps ErrInvalidResult.
//
// The answer is never trusted because it was "produced by our own request": the
// model can be fooled by the document it read.
func Parse(raw []byte) (Result, error) {
	// Steps 1 and 2: the keys and the types.
	var r Result
	if err := decodeExact(raw, fieldNames, &r); err != nil {
		return Result{}, err
	}

	// Step 3: the values.
	if err := r.check(); err != nil {
		return Result{}, err
	}

	return r, nil
}

// decodeExact decodes an answer that must be one JSON object with exactly the
// keys in names.
func decodeExact(raw []byte, names []string, into any) error {
	if len(raw) > MaxRawBytes {
		return invalid("the answer is too big")
	}

	var fields map[string]json.RawMessage
	if err := decodeOne(raw, &fields, false); err != nil {
		return err
	}
	if fields == nil { // the JSON was "null"
		return invalid("the answer is not an object")
	}
	for _, name := range names {
		if _, ok := fields[name]; !ok {
			return invalid("the field %q is missing", name)
		}
	}
	if len(fields) != len(names) {
		return invalid("the answer has a field that was not asked for")
	}

	// DisallowUnknownFields is a second guard for the check above.
	return decodeOne(raw, into, true)
}

// decodeOne decodes exactly one JSON value and nothing after it.
func decodeOne(raw []byte, into any, strict bool) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if strict {
		dec.DisallowUnknownFields()
	}

	if err := dec.Decode(into); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			return invalid("the field %q has the wrong type", typeErr.Field)
		}

		return invalid("the answer is not valid JSON of the expected shape")
	}

	// Anything after the value (a second answer, a "thanks") is refused.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return invalid("there is text after the answer")
	}

	return nil
}

// check validates the values and cleans the names. It changes r only to trim
// the names.
func (r *Result) check() error {
	if !isDocType(r.DocType) {
		return invalid("the document type is not one we know")
	}

	if err := r.checkParties(); err != nil {
		return err
	}

	if (r.AmountCents == nil) != (r.Currency == nil) {
		return invalid("the amount and the currency must come together")
	}
	if r.AmountCents != nil && (*r.AmountCents < 0 || *r.AmountCents > MaxAmountCents) {
		return invalid("the amount is out of range")
	}
	if r.Currency != nil && !isCurrency(*r.Currency) {
		return invalid("the currency is not three capital letters")
	}

	start, err := parseDate(r.StartDate)
	if err != nil {
		return invalid("the start date is not a real date (YYYY-MM-DD)")
	}
	end, err := parseDate(r.EndDate)
	if err != nil {
		return invalid("the end date is not a real date (YYYY-MM-DD)")
	}
	if start != nil && end != nil && end.Before(*start) {
		return invalid("the end date is before the start date")
	}

	if r.NoticePeriodDays != nil && (*r.NoticePeriodDays < 0 || *r.NoticePeriodDays > MaxNoticeDays) {
		return invalid("the notice period is out of range")
	}

	return nil
}

func (r *Result) checkParties() error {
	if r.Parties == nil {
		return invalid("the parties must be a list")
	}
	if len(r.Parties) > MaxParties {
		return invalid("there are too many parties")
	}

	for i, name := range r.Parties {
		name = strings.TrimSpace(name)

		if name == "" || utf8.RuneCountInString(name) > MaxPartyChars {
			return invalid("a party name is empty or too long")
		}
		// A control character (NUL, line break...) has no place in a name, and
		// PostgreSQL text cannot hold NUL.
		if strings.ContainsFunc(name, unicode.IsControl) {
			return invalid("a party name has a control character")
		}

		r.Parties[i] = name
	}

	return nil
}

func isDocType(s string) bool {
	for _, t := range DocTypes {
		if s == t {
			return true
		}
	}

	return false
}

func isCurrency(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := range len(s) {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}

	return true
}

// parseDate reads "YYYY-MM-DD". nil in, nil out. The round trip refuses forms
// that Go accepts but the database should not see.
func parseDate(s *string) (*time.Time, error) {
	if s == nil {
		return nil, nil //nolint:nilnil // nil means "no date", not an error
	}

	t, err := time.Parse(dateLayout, *s)
	if err != nil || t.Format(dateLayout) != *s {
		return nil, errors.New("not a date")
	}

	return &t, nil
}

// StartTime is the start date as a time at midnight UTC, or nil if unknown.
// The date was checked by Parse.
func (r Result) StartTime() *time.Time { t, _ := parseDate(r.StartDate); return t }

// EndTime is the end date as a time at midnight UTC, or nil if unknown.
func (r Result) EndTime() *time.Time { t, _ := parseDate(r.EndDate); return t }
