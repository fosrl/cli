package apicmd

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// field is one -f/-F flag value.
type field struct {
	raw   string
	typed bool // -F: true/false/null/numbers/@file are converted
}

type keyedValue struct {
	key   []string // a[b][] is ["a", "b", ""]
	value any
}

// parseFields turns -f/-F flags into keyed values, in order.
func parseFields(fields []field, stdin io.Reader) ([]keyedValue, error) {
	out := make([]keyedValue, 0, len(fields))
	for _, f := range fields {
		name, rawValue, ok := strings.Cut(f.raw, "=")
		if !ok {
			return nil, fmt.Errorf("field %q: expected key=value", f.raw)
		}
		key, err := parseKey(name)
		if err != nil {
			return nil, err
		}
		var value any = rawValue
		if f.typed {
			if value, err = typedValue(rawValue, stdin); err != nil {
				return nil, fmt.Errorf("field %q: %w", name, err)
			}
		}
		out = append(out, keyedValue{key: key, value: value})
	}
	return out, nil
}

// parseKey splits "a[b][]" into ["a", "b", ""].
func parseKey(name string) ([]string, error) {
	base, rest, _ := strings.Cut(name, "[")
	if base == "" {
		return nil, fmt.Errorf("field %q: empty key", name)
	}
	if strings.Contains(base, "]") {
		return nil, fmt.Errorf("field %q: malformed key", name)
	}
	key := []string{base}
	if rest == "" && !strings.Contains(name, "[") {
		return key, nil
	}
	rest = "[" + rest
	for rest != "" {
		if rest[0] != '[' {
			return nil, fmt.Errorf("field %q: malformed key", name)
		}
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return nil, fmt.Errorf("field %q: missing ]", name)
		}
		key = append(key, rest[1:end])
		rest = rest[end+1:]
	}
	for i, k := range key[:len(key)-1] {
		if k == "" && i > 0 {
			return nil, fmt.Errorf("field %q: [] is only supported at the end of a key", name)
		}
	}
	return key, nil
}

// typedValue converts a -F value the way `gh api` does: true, false and null
// become JSON literals, integers become numbers and @file reads a file
// (@- reads stdin).
func typedValue(v string, stdin io.Reader) (any, error) {
	switch v {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	}
	if strings.HasPrefix(v, "@") {
		var data []byte
		var err error
		if v == "@-" {
			data, err = io.ReadAll(stdin)
		} else {
			data, err = os.ReadFile(v[1:])
		}
		if err != nil {
			return nil, err
		}
		return string(data), nil
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n, nil
	}
	if n, err := strconv.ParseFloat(v, 64); err == nil && strings.ContainsAny(v, ".eE") {
		return n, nil
	}
	return v, nil
}

// buildBody nests keyed values into a JSON object.
func buildBody(values []keyedValue) (map[string]any, error) {
	root := map[string]any{}
	for _, kv := range values {
		if err := setNested(root, kv.key, kv.value); err != nil {
			return nil, err
		}
	}
	return root, nil
}

func setNested(obj map[string]any, key []string, value any) error {
	name := key[0]
	if len(key) == 1 {
		obj[name] = value
		return nil
	}
	if key[1] == "" { // name[] appends
		arr, _ := obj[name].([]any)
		if _, exists := obj[name]; exists && arr == nil {
			return fmt.Errorf("field %s: already set to a non-array value", name)
		}
		obj[name] = append(arr, value)
		return nil
	}
	child, exists := obj[name].(map[string]any)
	if !exists {
		if _, set := obj[name]; set {
			return fmt.Errorf("field %s: already set to a non-object value", name)
		}
		child = map[string]any{}
		obj[name] = child
	}
	return setNested(child, key[1:], value)
}

// addQuery appends keyed values to a query string. Nested keys are sent
// as written (a[b]=1); arrays repeat the key.
func addQuery(q url.Values, values []keyedValue) {
	for _, kv := range values {
		name := kv.key[0]
		for _, k := range kv.key[1:] {
			if k != "" {
				name += "[" + k + "]"
			}
		}
		var s string
		switch v := kv.value.(type) {
		case nil:
			s = ""
		case string:
			s = v
		default:
			s = fmt.Sprint(v)
		}
		q.Add(name, s)
	}
}
