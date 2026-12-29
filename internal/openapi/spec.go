// Package openapi loads the OpenAPI document a Pangolin integration API
// serves at /v1/openapi.json, matches request paths against it and renders
// operations as text, so `pangolin api` can tell people (and agents) which
// endpoints exist and what they take.
package openapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Methods are the HTTP methods an OpenAPI path item can hold, in the order
// they are listed.
var Methods = []string{"GET", "PUT", "POST", "PATCH", "DELETE"}

// Spec is the part of an OpenAPI 3.0 document the CLI uses.
type Spec struct {
	Tags []Tag
	// Operations in document order: by path, then by Methods order.
	Operations []*Operation
}

type Tag struct {
	Name string `json:"name"`
}

// Operation is one method on one path.
type Operation struct {
	Method      string
	Path        string
	Summary     string       `json:"summary"`
	Description string       `json:"description"`
	Tags        []string     `json:"tags"`
	Deprecated  bool         `json:"deprecated"`
	Parameters  []Parameter  `json:"parameters"`
	RequestBody *RequestBody `json:"requestBody"`
	// Responses keyed by status code ("200", "201", "default").
	Responses map[string]Response `json:"responses"`
	// Raw is the operation object as the spec has it.
	Raw json.RawMessage `json:"-"`
}

type Parameter struct {
	Name        string  `json:"name"`
	In          string  `json:"in"`
	Description string  `json:"description"`
	Required    bool    `json:"required"`
	Schema      *Schema `json:"schema"`
}

type RequestBody struct {
	Required bool                 `json:"required"`
	Content  map[string]MediaType `json:"content"`
}

type Response struct {
	Description string               `json:"description"`
	Content     map[string]MediaType `json:"content"`
}

type MediaType struct {
	Schema  *Schema         `json:"schema"`
	Example json.RawMessage `json:"example"`
}

// Schema is a JSON schema as zod-to-openapi emits it. Properties keep their
// document order so fields are listed the way the server declares them.
type Schema struct {
	Ref         string          `json:"$ref"`
	Type        string          `json:"type"`
	Format      string          `json:"format"`
	Description string          `json:"description"`
	Enum        []any           `json:"enum"`
	Nullable    bool            `json:"nullable"`
	Default     json.RawMessage `json:"default"`
	Example     json.RawMessage `json:"example"`
	Pattern     string          `json:"pattern"`
	MinLength   *int            `json:"minLength"`
	MaxLength   *int            `json:"maxLength"`
	MinItems    *int            `json:"minItems"`
	MaxItems    *int            `json:"maxItems"`
	Minimum     *float64        `json:"minimum"`
	Maximum     *float64        `json:"maximum"`
	// OpenAPI 3.0 makes these booleans; 3.1 makes them numbers.
	ExclusiveMinimum json.RawMessage `json:"exclusiveMinimum"`
	ExclusiveMaximum json.RawMessage `json:"exclusiveMaximum"`
	Items            *Schema         `json:"items"`
	Required         []string        `json:"required"`
	OneOf            []*Schema       `json:"oneOf"`
	AnyOf            []*Schema       `json:"anyOf"`
	AllOf            []*Schema       `json:"allOf"`

	// AdditionalSchema is additionalProperties when it is a schema rather
	// than a boolean.
	AdditionalSchema *Schema `json:"-"`
	// Properties in document order.
	Properties []Property `json:"-"`
}

type Property struct {
	Name   string
	Schema *Schema
}

// Property returns the named property, or nil.
func (s *Schema) Property(name string) *Schema {
	for _, p := range s.Properties {
		if p.Name == name {
			return p.Schema
		}
	}
	return nil
}

// IsRequired reports whether name is in the schema's required list.
func (s *Schema) IsRequired(name string) bool {
	for _, r := range s.Required {
		if r == name {
			return true
		}
	}
	return false
}

func (s *Schema) UnmarshalJSON(data []byte) error {
	type plain Schema
	var aux struct {
		*plain
		Properties           json.RawMessage `json:"properties"`
		AdditionalProperties json.RawMessage `json:"additionalProperties"`
	}
	aux.plain = (*plain)(s)
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	if len(aux.Properties) > 0 && !bytes.Equal(aux.Properties, []byte("null")) {
		props, err := orderedProperties(aux.Properties)
		if err != nil {
			return fmt.Errorf("properties: %w", err)
		}
		s.Properties = props
	}

	if ap := bytes.TrimSpace(aux.AdditionalProperties); len(ap) > 0 && ap[0] == '{' {
		var sub Schema
		if err := json.Unmarshal(ap, &sub); err != nil {
			return fmt.Errorf("additionalProperties: %w", err)
		}
		s.AdditionalSchema = &sub
	}
	return nil
}

// orderedProperties decodes a JSON object of schemas, keeping key order.
func orderedProperties(raw json.RawMessage) ([]Property, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil { // {
		return nil, err
	}
	var out []Property
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("unexpected key %v", tok)
		}
		var sub Schema
		if err := dec.Decode(&sub); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out = append(out, Property{Name: name, Schema: &sub})
	}
	return out, nil
}

// Parse reads an OpenAPI JSON document.
func Parse(data []byte) (*Spec, error) {
	var doc struct {
		Tags  []Tag                                 `json:"tags"`
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("invalid OpenAPI document: %w", err)
	}
	if doc.Paths == nil {
		return nil, fmt.Errorf("invalid OpenAPI document: no paths")
	}

	paths := make([]string, 0, len(doc.Paths))
	for p := range doc.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	spec := &Spec{Tags: doc.Tags}
	for _, p := range paths {
		item := doc.Paths[p]

		// Parameters on the path item apply to every operation on it.
		var shared []Parameter
		if raw, ok := item["parameters"]; ok {
			if err := json.Unmarshal(raw, &shared); err != nil {
				return nil, fmt.Errorf("%s parameters: %w", p, err)
			}
		}

		for _, method := range Methods {
			raw, ok := item[strings.ToLower(method)]
			if !ok {
				continue
			}
			op := &Operation{}
			if err := json.Unmarshal(raw, op); err != nil {
				return nil, fmt.Errorf("%s %s: %w", method, p, err)
			}
			op.Method = method
			op.Path = p
			op.Raw = raw
			op.Parameters = mergeParameters(shared, op.Parameters)
			spec.Operations = append(spec.Operations, op)
		}
	}
	return spec, nil
}

func mergeParameters(shared, own []Parameter) []Parameter {
	if len(shared) == 0 {
		return own
	}
	out := append([]Parameter{}, own...)
	for _, s := range shared {
		found := false
		for _, o := range own {
			if o.Name == s.Name && o.In == s.In {
				found = true
				break
			}
		}
		if !found {
			out = append(out, s)
		}
	}
	return out
}

// Find returns the operation declared for method on the exact template path.
func (s *Spec) Find(method, templatePath string) *Operation {
	method = strings.ToUpper(method)
	for _, op := range s.Operations {
		if op.Method == method && op.Path == templatePath {
			return op
		}
	}
	return nil
}

// Short is the operation's one-line description.
func (op *Operation) Short() string {
	text := op.Summary
	if text == "" {
		text = op.Description
	}
	text = strings.TrimSpace(text)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = strings.TrimSpace(text[:i])
	}
	return text
}

// Tag is the operation's first tag, or "Other".
func (op *Operation) Tag() string {
	if len(op.Tags) > 0 && op.Tags[0] != "" {
		return op.Tags[0]
	}
	return "Other"
}

// JSONBody returns the application/json request body, if any.
func (op *Operation) JSONBody() *MediaType {
	if op.RequestBody == nil {
		return nil
	}
	return jsonMedia(op.RequestBody.Content)
}

func jsonMedia(content map[string]MediaType) *MediaType {
	if mt, ok := content["application/json"]; ok {
		return &mt
	}
	for ct, mt := range content {
		if strings.Contains(ct, "json") {
			return &mt
		}
	}
	return nil
}

// SuccessResponse returns the lowest 2xx response, with its status code.
func (op *Operation) SuccessResponse() (string, *Response) {
	codes := make([]string, 0, len(op.Responses))
	for code := range op.Responses {
		if strings.HasPrefix(code, "2") {
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 {
		return "", nil
	}
	sort.Strings(codes)
	r := op.Responses[codes[0]]
	return codes[0], &r
}
