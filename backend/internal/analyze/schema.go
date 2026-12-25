package analyze

import (
	"encoding/json"
	"fmt"
)

// SchemaName is the name the provider shows for the schema.
const SchemaName = "document_extraction"

// Schema is the JSON Schema we send to the provider: it tells the model the
// exact shape of the answer. It follows the rules of "strict" structured
// outputs: an object with no extra fields, and every field required (a value
// that is not known is null, not missing).
//
// The limits that need more keywords (list size, text length, number range)
// are not in the schema, because strict mode does not accept all of them.
// Parse enforces them. The schema is a request, Parse is the check.
func Schema() json.RawMessage { return schema }

var schema = buildSchema()

func buildSchema() json.RawMessage {
	nullable := func(kind, description string) map[string]any {
		return map[string]any{"type": []string{kind, "null"}, "description": description}
	}

	s := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             fieldNames,
		"properties": map[string]any{
			"doc_type": map[string]any{
				"type":        "string",
				"enum":        DocTypes,
				"description": "The kind of document. Use \"other\" if none of the others fits.",
			},
			"parties": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": fmt.Sprintf("Names of the companies and people in the document, at most %d, each at most %d characters. Empty list if none.", MaxParties, MaxPartyChars),
			},
			"amount_cents": nullable("integer", "The main amount of the document in cents (12500.00 is 1250000), not negative. null if the document has none."),
			"currency":     nullable("string", "The ISO 4217 code of the amount, three capital letters, such as EUR. null if there is no amount."),
			"start_date":   nullable("string", "The date the contract or period starts, as YYYY-MM-DD. A payment due date, an invoice date or a signature date does not count. null if not stated."),
			"end_date":     nullable("string", "The date the contract or period ends, as YYYY-MM-DD. A payment due date, an invoice date or a signature date does not count. null if not stated."),
			"notice_period_days": nullable("integer",
				"The notice period to end the contract, in days, from 0 to 3650. null if not stated."),
		},
	}

	raw, err := json.Marshal(s)
	if err != nil {
		// Only fixed data goes in: this cannot happen.
		panic("analyze: cannot build the schema: " + err.Error())
	}

	return raw
}
