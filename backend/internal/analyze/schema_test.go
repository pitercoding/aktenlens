package analyze_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pitercoding/aktenlens/backend/internal/analyze"
)

type schemaProperty struct {
	Type        any      `json:"type"`
	Enum        []string `json:"enum"`
	Description string   `json:"description"`
}

type schemaDoc struct {
	Type                 string                    `json:"type"`
	Properties           map[string]schemaProperty `json:"properties"`
	Required             []string                  `json:"required"`
	AdditionalProperties *bool                     `json:"additionalProperties"`
}

func loadSchema(t *testing.T) schemaDoc {
	t.Helper()

	var s schemaDoc
	if err := json.Unmarshal(analyze.Schema(), &s); err != nil {
		t.Fatalf("the schema is not valid JSON: %v", err)
	}

	return s
}

// jsonTags lists the JSON names of the fields of Result.
func jsonTags(t *testing.T) []string {
	t.Helper()

	var tags []string

	typ := reflect.TypeFor[analyze.Result]()
	for i := range typ.NumField() {
		tag, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if tag == "" || tag == "-" {
			t.Fatalf("field %s has no json tag", typ.Field(i).Name)
		}
		tags = append(tags, tag)
	}

	return tags
}

func TestSchemaIsAnObjectWithNoExtraFields(t *testing.T) {
	s := loadSchema(t)

	if s.Type != "object" {
		t.Fatalf("the schema must describe an object, got %q", s.Type)
	}
	// The provider refuses (strict mode) or ignores a schema that allows extra fields.
	if s.AdditionalProperties == nil || *s.AdditionalProperties {
		t.Fatal(`the schema must set "additionalProperties": false`)
	}
}

// The schema we send and the struct we read must describe the same fields,
// or the model would answer in a shape that Parse refuses.
func TestSchemaMatchesTheResultStruct(t *testing.T) {
	s := loadSchema(t)
	tags := jsonTags(t)

	var props []string
	for name := range s.Properties {
		props = append(props, name)
	}

	slices.Sort(tags)
	slices.Sort(props)
	if !slices.Equal(tags, props) {
		t.Fatalf("the schema has %v, the struct has %v", props, tags)
	}
}

// Strict mode needs every field in "required". "Not known" is a null, not a
// missing field (Parse also refuses a missing field).
func TestSchemaRequiresEveryField(t *testing.T) {
	s := loadSchema(t)

	required := slices.Clone(s.Required)
	var props []string
	for name := range s.Properties {
		props = append(props, name)
	}

	slices.Sort(required)
	slices.Sort(props)
	if !slices.Equal(required, props) {
		t.Fatalf("required is %v, the properties are %v", required, props)
	}
}

func TestSchemaDocTypesAreTheKnownTypes(t *testing.T) {
	s := loadSchema(t)

	got := slices.Clone(s.Properties["doc_type"].Enum)
	want := slices.Clone(analyze.DocTypes)
	slices.Sort(got)
	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Fatalf("the schema has %v, the code has %v", got, want)
	}
}

// The model's answer is data, so the Fake and the schema are the only
// documentation of what a good answer looks like. Keep them honest.
func TestEveryKnownDocTypeIsAccepted(t *testing.T) {
	for _, docType := range analyze.DocTypes {
		_, err := analyze.Parse(answer(t, func(m map[string]any) { m["doc_type"] = docType }))
		if err != nil {
			t.Errorf("type %q must be accepted: %v", docType, err)
		}
	}
}
