package analyze_test

import (
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
)

// Seen in production: the model filled the end date of an invoice with its
// payment due date. The two dates are a term, and both the rules and the schema
// must say what is not one.
func TestTheModelIsToldThatADueDateIsNotAnEndDate(t *testing.T) {
	places := map[string]string{
		"system prompt": analyze.BuildMessages("text", 100)[0].Content,
		"start_date":    loadSchema(t).Properties["start_date"].Description,
		"end_date":      loadSchema(t).Properties["end_date"].Description,
	}

	for name, text := range places {
		for _, want := range []string{"payment due date", "invoice date", "signature date"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s must say that a %s does not count, got %q", name, want, text)
			}
		}
	}
}
