package openapi

import (
	"sort"
	"strings"
)

// NormalizePath turns what someone typed (with or without a leading slash,
// an /api/v1 or /v1 prefix, a query string or a trailing slash) into a path comparable
// with the spec's paths.
// PathPrefixes are the API roots a path may start with, longest first: the
// integration API on the dashboard domain, the dashboard API, and the
// integration API on its own domain.
var PathPrefixes = []string{"/api/v1/integration", "/api/v1", "/v1"}

func NormalizePath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	p = "/" + strings.Trim(p, "/")
	for _, prefix := range PathPrefixes {
		if p == prefix {
			return "/"
		}
		if rest, ok := strings.CutPrefix(p, prefix+"/"); ok {
			return "/" + rest
		}
	}
	return p
}

func segments(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func isParam(seg string) bool {
	return strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}")
}

// matchScore reports whether path fits template, and how many of the
// template's segments are literals (more literals is a closer match).
// A path segment that is itself a placeholder only fits a placeholder.
func matchScore(template, path string) (int, bool) {
	ts, ps := segments(template), segments(path)
	if len(ts) != len(ps) {
		return 0, false
	}
	literals := 0
	for i := range ts {
		switch {
		case isParam(ts[i]):
			if ps[i] == "" {
				return 0, false
			}
		case ts[i] == ps[i]:
			literals++
		default:
			return 0, false
		}
	}
	return literals, true
}

// MatchPaths returns the template paths that path fits, closest first.
// path may be a template itself or a concrete path such as /site/12.
func (s *Spec) MatchPaths(path string) []string {
	path = NormalizePath(path)
	type scored struct {
		path  string
		score int
	}
	seen := map[string]bool{}
	var found []scored
	for _, op := range s.Operations {
		if seen[op.Path] {
			continue
		}
		if score, ok := matchScore(op.Path, path); ok {
			seen[op.Path] = true
			found = append(found, scored{op.Path, score})
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].score > found[j].score })
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.path
	}
	return out
}

// Resolve finds the operation for method on path, which may be concrete.
// When no operation has that method, it returns the closest template path
// that matched (if any) so callers can list the methods it does accept.
func (s *Spec) Resolve(method, path string) (*Operation, string) {
	matches := s.MatchPaths(path)
	for _, tp := range matches {
		if op := s.Find(method, tp); op != nil {
			return op, tp
		}
	}
	if len(matches) > 0 {
		return nil, matches[0]
	}
	return nil, ""
}

// MethodsFor lists the methods declared on a template path.
func (s *Spec) MethodsFor(templatePath string) []string {
	var out []string
	for _, op := range s.Operations {
		if op.Path == templatePath {
			out = append(out, op.Method)
		}
	}
	return out
}

// SearchOptions filters Search.
type SearchOptions struct {
	// Terms must all match: a term starting with "/" matches paths it fits
	// (or path prefixes); any other term is a case-insensitive substring of
	// the method, path, description or tags.
	Terms []string
	// Tag, when set, keeps only operations with this tag (case-insensitive).
	Tag string
	// Deprecated keeps deprecated operations, which are hidden otherwise.
	Deprecated bool
}

// Search returns the operations matching opts, in document order.
func (s *Spec) Search(opts SearchOptions) []*Operation {
	var out []*Operation
	for _, op := range s.Operations {
		if op.Deprecated && !opts.Deprecated {
			continue
		}
		if opts.Tag != "" && !hasTag(op, opts.Tag) {
			continue
		}
		if !matchesTerms(op, opts.Terms) {
			continue
		}
		out = append(out, op)
	}
	return out
}

func hasTag(op *Operation, tag string) bool {
	for _, t := range op.Tags {
		if strings.EqualFold(t, tag) {
			return true
		}
	}
	return false
}

func matchesTerms(op *Operation, terms []string) bool {
	hay := strings.ToLower(op.Method + " " + op.Path + " " + op.Summary + " " + op.Description + " " + strings.Join(op.Tags, " "))
	for _, term := range terms {
		if term == "" {
			continue
		}
		if strings.HasPrefix(term, "/") {
			if !pathTermMatches(op.Path, term) {
				return false
			}
			continue
		}
		if !strings.Contains(hay, strings.ToLower(term)) {
			return false
		}
	}
	return true
}

// pathTermMatches reports whether the template fits the path term, or
// starts with it (so /org/{orgId}/site lists everything under it).
func pathTermMatches(template, term string) bool {
	term = NormalizePath(term)
	if _, ok := matchScore(template, term); ok {
		return true
	}
	ts, ps := segments(template), segments(term)
	if len(ps) >= len(ts) {
		return false
	}
	_, ok := matchScore(strings.Join(ts[:len(ps)], "/"), strings.Join(ps, "/"))
	return ok
}
