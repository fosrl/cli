package openapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// maxDepth stops runaway nesting when rendering schemas.
const maxDepth = 8

// RenderOperation writes a plain-text description of op: its parameters,
// request body fields and the shape of its successful response.
func RenderOperation(w io.Writer, op *Operation) {
	fmt.Fprintf(w, "%s %s\n", op.Method, op.Path)
	if op.Deprecated {
		fmt.Fprintln(w, "DEPRECATED")
	}
	if op.Summary != "" {
		fmt.Fprintln(w, strings.TrimSpace(op.Summary))
	}
	if op.Description != "" && op.Description != op.Summary {
		fmt.Fprintln(w, strings.TrimSpace(op.Description))
	}
	if len(op.Tags) > 0 {
		fmt.Fprintf(w, "Tag: %s\n", strings.Join(op.Tags, ", "))
	}

	for _, in := range []string{"path", "query", "header"} {
		var params []Parameter
		for _, p := range op.Parameters {
			if p.In == in {
				params = append(params, p)
			}
		}
		if len(params) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s parameters:\n", capitalize(in))
		for _, p := range params {
			s := p.Schema
			if s == nil {
				s = &Schema{}
			}
			if s.Description == "" {
				s2 := *s
				s2.Description = p.Description
				s = &s2
			}
			writeField(w, 1, p.Name, s, p.Required || in == "path", 0)
		}
	}

	if body := op.JSONBody(); body != nil && body.Schema != nil {
		required := ""
		if op.RequestBody.Required {
			required = ", required"
		}
		fmt.Fprintf(w, "\nRequest body (JSON%s):\n", required)
		writeSchemaBody(w, 1, body.Schema, 0)
		if ex := compactJSON(body.Example); ex != "" {
			fmt.Fprintf(w, "\nExample body:\n  %s\n", ex)
		}
	}

	if code, resp := op.SuccessResponse(); resp != nil {
		mt := jsonMedia(resp.Content)
		if mt != nil && mt.Schema != nil {
			schema := mt.Schema
			// Every response is wrapped in {data, success, error, message,
			// status}; only data differs between endpoints.
			if data := schema.Property("data"); data != nil && schema.Property("success") != nil {
				fmt.Fprintf(w, "\nResponse %s, the \"data\" field (the reply is wrapped in {data, success, error, message, status}):\n", code)
				schema = data
			} else {
				fmt.Fprintf(w, "\nResponse %s:\n", code)
			}
			if !writeSchemaBody(w, 1, schema, 0) {
				fmt.Fprintf(w, "  %s\n", typeLabel(schema))
			}
		}
	}

	fmt.Fprintf(w, "\nCall it:\n  %s\n", ExampleCommand(op))
}

// ExampleCommand is a `pangolin api` command line for op.
func ExampleCommand(op *Operation) string {
	var b strings.Builder
	b.WriteString("pangolin api ")
	if op.Method != "GET" {
		b.WriteString("-X " + op.Method + " ")
	}
	b.WriteString(op.Path)

	if body := op.JSONBody(); body != nil && body.Schema != nil {
		if ex := compactJSON(body.Example); ex != "" {
			b.WriteString(" --input - <<'EOF'\n  " + ex + "\n  EOF")
			return b.String()
		}
		for _, p := range body.Schema.Properties {
			if body.Schema.IsRequired(p.Name) {
				flag := "-F"
				if p.Schema.Type == "string" {
					flag = "-f"
				}
				fmt.Fprintf(&b, " %s %s=<%s>", flag, p.Name, typeLabel(p.Schema))
			}
		}
		return b.String()
	}

	for _, p := range op.Parameters {
		if p.In == "query" && p.Required {
			fmt.Fprintf(&b, " -f %s=<value>", p.Name)
		}
	}
	return b.String()
}

// writeSchemaBody writes an object's fields (or an array's item fields).
// It reports whether it wrote anything.
func writeSchemaBody(w io.Writer, indent int, s *Schema, depth int) bool {
	if s == nil || depth > maxDepth {
		return false
	}
	s = flattenAllOf(s)
	switch {
	case len(s.Properties) > 0:
		for _, p := range s.Properties {
			writeField(w, indent, p.Name, p.Schema, s.IsRequired(p.Name), depth)
		}
		return true
	case s.Type == "array" && s.Items != nil:
		items := flattenAllOf(s.Items)
		if len(items.Properties) > 0 {
			fmt.Fprintf(w, "%sarray of objects with:\n", pad(indent))
			writeSchemaBody(w, indent+1, items, depth+1)
			return true
		}
		return false
	case len(s.OneOf) > 0 || len(s.AnyOf) > 0:
		variants := s.OneOf
		if len(variants) == 0 {
			variants = s.AnyOf
		}
		for i, v := range variants {
			fmt.Fprintf(w, "%sone of, option %d: %s\n", pad(indent), i+1, typeLabel(v))
			writeSchemaBody(w, indent+1, v, depth+1)
		}
		return true
	}
	return false
}

func writeField(w io.Writer, indent int, name string, s *Schema, required bool, depth int) {
	if s == nil {
		s = &Schema{}
	}
	s = flattenAllOf(s)

	var b strings.Builder
	b.WriteString(pad(indent))
	b.WriteString(name)
	b.WriteString(" (")
	b.WriteString(typeLabel(s))
	if required {
		b.WriteString(", required")
	}
	b.WriteString(")")

	desc := oneLine(s.Description)
	limits := strings.Join(constraints(s), "; ")
	switch {
	case desc != "" && limits != "":
		sep := "; "
		if strings.HasSuffix(desc, ".") {
			sep = " "
		}
		b.WriteString(": " + desc + sep + limits)
	case desc != "":
		b.WriteString(": " + desc)
	case limits != "":
		b.WriteString(": " + limits)
	}
	fmt.Fprintln(w, b.String())

	if depth >= maxDepth {
		return
	}
	switch {
	case len(s.Properties) > 0, len(s.OneOf) > 0, len(s.AnyOf) > 0:
		writeSchemaBody(w, indent+1, s, depth+1)
	case s.Type == "array" && s.Items != nil:
		items := flattenAllOf(s.Items)
		if len(items.Properties) > 0 || len(items.OneOf) > 0 || len(items.AnyOf) > 0 {
			writeSchemaBody(w, indent+1, items, depth+1)
		}
	case s.AdditionalSchema != nil:
		writeSchemaBody(w, indent+1, s.AdditionalSchema, depth+1)
	}
}

// typeLabel is a short type name such as "string", "integer | null",
// "array of string" or `"newt" | "local"`.
func typeLabel(s *Schema) string {
	if s == nil {
		return "any"
	}
	s = flattenAllOf(s)
	var label string
	switch {
	case s.Ref != "":
		label = s.Ref[strings.LastIndex(s.Ref, "/")+1:]
	case len(s.Enum) > 0:
		vals := make([]string, len(s.Enum))
		for i, v := range s.Enum {
			raw, _ := json.Marshal(v)
			vals[i] = string(raw)
		}
		label = strings.Join(vals, " | ")
	case len(s.OneOf) > 0 || len(s.AnyOf) > 0:
		variants := s.OneOf
		if len(variants) == 0 {
			variants = s.AnyOf
		}
		parts := make([]string, 0, len(variants))
		seen := map[string]bool{}
		for _, v := range variants {
			l := typeLabel(v)
			if !seen[l] {
				seen[l] = true
				parts = append(parts, l)
			}
		}
		label = strings.Join(parts, " | ")
	case s.Type == "array":
		label = "array of " + typeLabel(s.Items)
		if s.Items == nil {
			label = "array"
		}
	case s.Type == "object" && len(s.Properties) == 0 && s.AdditionalSchema != nil:
		label = "map of string to " + typeLabel(s.AdditionalSchema)
	case s.Type != "":
		label = s.Type
		if s.Format != "" {
			label += " (" + s.Format + ")"
		}
	case len(s.Properties) > 0:
		label = "object"
	default:
		label = "any"
	}
	if s.Nullable && !strings.HasSuffix(label, "null") {
		label += " | null"
	}
	return label
}

func constraints(s *Schema) []string {
	var out []string
	switch {
	case s.MinLength != nil && s.MaxLength != nil:
		out = append(out, fmt.Sprintf("%d-%d chars", *s.MinLength, *s.MaxLength))
	case s.MinLength != nil:
		out = append(out, fmt.Sprintf("at least %d chars", *s.MinLength))
	case s.MaxLength != nil:
		out = append(out, fmt.Sprintf("at most %d chars", *s.MaxLength))
	}
	switch {
	case s.MinItems != nil && s.MaxItems != nil:
		out = append(out, fmt.Sprintf("%d-%d items", *s.MinItems, *s.MaxItems))
	case s.MinItems != nil:
		out = append(out, fmt.Sprintf("at least %d items", *s.MinItems))
	case s.MaxItems != nil:
		out = append(out, fmt.Sprintf("at most %d items", *s.MaxItems))
	}
	if s.Minimum != nil {
		op := ">="
		if exclusive(s.ExclusiveMinimum) {
			op = ">"
		}
		out = append(out, fmt.Sprintf("%s %s", op, num(*s.Minimum)))
	} else if v, ok := exclusiveNumber(s.ExclusiveMinimum); ok {
		out = append(out, "> "+num(v))
	}
	if s.Maximum != nil {
		op := "<="
		if exclusive(s.ExclusiveMaximum) {
			op = "<"
		}
		out = append(out, fmt.Sprintf("%s %s", op, num(*s.Maximum)))
	} else if v, ok := exclusiveNumber(s.ExclusiveMaximum); ok {
		out = append(out, "< "+num(v))
	}
	if s.Pattern != "" {
		out = append(out, "pattern "+s.Pattern)
	}
	if d := compactJSON(s.Default); d != "" {
		out = append(out, "default "+d)
	}
	return out
}

func exclusive(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("true"))
}

func exclusiveNumber(raw json.RawMessage) (float64, bool) {
	var v float64
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return 0, false
	}
	return v, true
}

func num(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// flattenAllOf merges allOf members into one schema so their properties
// render together.
func flattenAllOf(s *Schema) *Schema {
	if s == nil || len(s.AllOf) == 0 {
		return s
	}
	merged := *s
	merged.AllOf = nil
	for _, part := range s.AllOf {
		part = flattenAllOf(part)
		if part == nil {
			continue
		}
		if merged.Type == "" {
			merged.Type = part.Type
		}
		if merged.Description == "" {
			merged.Description = part.Description
		}
		merged.Properties = append(merged.Properties, part.Properties...)
		merged.Required = append(merged.Required, part.Required...)
		merged.Nullable = merged.Nullable || part.Nullable
	}
	return &merged
}

func compactJSON(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func pad(indent int) string {
	return strings.Repeat("  ", indent)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
