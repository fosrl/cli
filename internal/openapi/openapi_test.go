package openapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testSpec = `{
  "openapi": "3.0.0",
  "tags": [{"name": "Site"}, {"name": "Organization"}],
  "paths": {
    "/org/{orgId}/site": {
      "put": {
        "description": "Create a new site.",
        "tags": ["Site"],
        "parameters": [{"name": "orgId", "in": "path", "required": true, "schema": {"type": "string"}}],
        "requestBody": {"content": {"application/json": {
          "example": {"name": "My Site", "type": "newt"},
          "schema": {"type": "object", "required": ["name", "type"], "properties": {
            "name": {"type": "string", "minLength": 1, "maxLength": 255},
            "exitNodeId": {"type": "integer", "minimum": 0, "exclusiveMinimum": true},
            "type": {"type": "string", "enum": ["newt", "wireguard", "local"]},
            "targets": {"type": "array", "items": {"type": "object", "required": ["ip"], "properties": {
              "ip": {"type": "string", "description": "Target address."},
              "port": {"type": "integer", "maximum": 65535}
            }}}
          }}
        }}},
        "responses": {"201": {"description": "ok", "content": {"application/json": {"schema": {
          "type": "object", "properties": {
            "data": {"type": "object", "nullable": true, "properties": {
              "siteId": {"type": "integer", "description": "Numeric ID of the site."},
              "status": {"type": "string", "enum": ["approved", "pending", null], "nullable": true}
            }},
            "success": {"type": "boolean"}
          }
        }}}}}
      }
    },
    "/org/{orgId}/site/{niceId}": {
      "get": {"description": "Get a site by niceId.", "tags": ["Site"], "responses": {}}
    },
    "/org/{orgId}/sites": {
      "get": {"description": "List all sites in an organization\nMore text.", "tags": ["Site"],
        "parameters": [{"name": "pageSize", "in": "query", "description": "Number of items per page", "schema": {"type": "integer", "default": 20}}],
        "responses": {}}
    },
    "/site/{siteId}": {
      "parameters": [{"name": "siteId", "in": "path", "required": true, "schema": {"type": "integer"}}],
      "get": {"description": "Get a site.", "tags": ["Site"], "responses": {}},
      "post": {"description": "Update a site.", "tags": ["Site"], "responses": {}},
      "delete": {"description": "Delete a site.", "tags": ["Site"], "responses": {}}
    },
    "/resource/{resourceId}": {
      "get": {"description": "Old resource route.", "tags": ["Public Resource (Legacy)"], "deprecated": true, "responses": {}}
    },
    "/org/{orgId}": {
      "get": {"description": "Get an organization.", "tags": ["Organization"], "responses": {}}
    }
  }
}`

func mustParse(t *testing.T) *Spec {
	t.Helper()
	spec, err := Parse([]byte(testSpec))
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func TestParseKeepsPropertyOrderAndPathParameters(t *testing.T) {
	spec := mustParse(t)
	op := spec.Find("PUT", "/org/{orgId}/site")
	if op == nil {
		t.Fatal("PUT /org/{orgId}/site not found")
	}
	var names []string
	for _, p := range op.JSONBody().Schema.Properties {
		names = append(names, p.Name)
	}
	if got := strings.Join(names, ","); got != "name,exitNodeId,type,targets" {
		t.Errorf("property order = %s", got)
	}

	del := spec.Find("DELETE", "/site/{siteId}")
	if del == nil || len(del.Parameters) != 1 || del.Parameters[0].Name != "siteId" {
		t.Errorf("path-item parameters not applied: %+v", del)
	}
	if len(op.Raw) == 0 {
		t.Error("Raw not kept")
	}
}

func TestNormalizePath(t *testing.T) {
	cases := map[string]string{
		"site/12":             "/site/12",
		"/v1/site/12/":        "/site/12",
		"/site/12?x=1":        "/site/12",
		"/v1":                 "/",
		"/api/v1/site/12":     "/site/12",
		"api/v1":              "/",
		"/org/{orgId}/sites":  "/org/{orgId}/sites",
		"v1/org/acme/sites#a": "/org/acme/sites",
	}
	for in, want := range cases {
		if got := NormalizePath(in); got != want {
			t.Errorf("NormalizePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolvePrefersLiteralSegments(t *testing.T) {
	spec := mustParse(t)

	// "sites" is a literal in /org/{orgId}/sites and only a value in
	// /org/{orgId}/site/{niceId}, which has a different length anyway;
	// /org/acme/site/x must still pick the niceId route.
	op, tp := spec.Resolve("GET", "/org/acme/sites")
	if op == nil || tp != "/org/{orgId}/sites" {
		t.Errorf("Resolve sites = %v %q", op, tp)
	}
	op, tp = spec.Resolve("GET", "/v1/org/acme/site/office")
	if op == nil || tp != "/org/{orgId}/site/{niceId}" {
		t.Errorf("Resolve niceId = %v %q", op, tp)
	}

	op, tp = spec.Resolve("PATCH", "/site/12")
	if op != nil || tp != "/site/{siteId}" {
		t.Errorf("wrong method: got %v %q", op, tp)
	}
	if got := strings.Join(spec.MethodsFor(tp), ","); got != "GET,POST,DELETE" {
		t.Errorf("MethodsFor = %s", got)
	}

	if _, tp := spec.Resolve("GET", "/nope/1"); tp != "" {
		t.Errorf("unknown path matched %q", tp)
	}
}

func TestSearch(t *testing.T) {
	spec := mustParse(t)
	paths := func(ops []*Operation) string {
		var out []string
		for _, op := range ops {
			out = append(out, op.Method+" "+op.Path)
		}
		return strings.Join(out, "; ")
	}

	if got := paths(spec.Search(SearchOptions{Terms: []string{"put", "SITE"}})); got != "PUT /org/{orgId}/site" {
		t.Errorf("terms: %s", got)
	}
	if got := paths(spec.Search(SearchOptions{Terms: []string{"/site/12"}})); got != "GET /site/{siteId}; POST /site/{siteId}; DELETE /site/{siteId}" {
		t.Errorf("concrete path: %s", got)
	}
	// A path prefix lists what is under it.
	got := paths(spec.Search(SearchOptions{Terms: []string{"/org/acme"}}))
	for _, want := range []string{"GET /org/{orgId}", "GET /org/{orgId}/sites", "PUT /org/{orgId}/site"} {
		if !strings.Contains(got, want) {
			t.Errorf("prefix search missing %s: %s", want, got)
		}
	}
	if got := paths(spec.Search(SearchOptions{Tag: "organization"})); got != "GET /org/{orgId}" {
		t.Errorf("tag: %s", got)
	}
	if got := paths(spec.Search(SearchOptions{Terms: []string{"resource"}})); got != "" {
		t.Errorf("deprecated shown by default: %s", got)
	}
	if got := paths(spec.Search(SearchOptions{Terms: []string{"resource"}, Deprecated: true})); got != "GET /resource/{resourceId}" {
		t.Errorf("deprecated: %s", got)
	}
}

func TestRenderOperation(t *testing.T) {
	spec := mustParse(t)
	var b strings.Builder
	RenderOperation(&b, spec.Find("PUT", "/org/{orgId}/site"))
	out := b.String()

	for _, want := range []string{
		"PUT /org/{orgId}/site\n",
		"  orgId (string, required)\n",
		"  name (string, required): 1-255 chars\n",
		"  exitNodeId (integer): > 0\n",
		`  type ("newt" | "wireguard" | "local", required)` + "\n",
		"  targets (array of object)\n",
		"    ip (string, required): Target address.\n",
		"    port (integer): <= 65535\n",
		`Response 201, the "data" field`,
		"  siteId (integer): Numeric ID of the site.\n",
		`  status ("approved" | "pending" | null)` + "\n",
		`{"name":"My Site","type":"newt"}`,
		"pangolin api -X PUT /org/{orgId}/site --input - <<'EOF'",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	b.Reset()
	RenderOperation(&b, spec.Find("GET", "/org/{orgId}/sites"))
	if !strings.Contains(b.String(), "  pageSize (integer): Number of items per page; default 20\n") {
		t.Errorf("query parameter rendering:\n%s", b.String())
	}
	if got := spec.Find("GET", "/org/{orgId}/sites").Short(); got != "List all sites in an organization" {
		t.Errorf("Short = %q", got)
	}
}

func TestLoaderCachesAndFallsBack(t *testing.T) {
	var hits atomic.Int32
	fail := atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(testSpec))
	}))
	defer srv.Close()

	dir := t.TempDir()
	l := &Loader{SpecURL: srv.URL + "/v1/openapi.json", CacheDir: dir}
	ctx := context.Background()

	if _, err := l.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Errorf("fresh cache not used: %d downloads", hits.Load())
	}

	// Age the cache past the TTL with the server down: the stale copy is
	// used and a warning given.
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) != 1 {
		t.Fatalf("cache files: %v", files)
	}
	old := time.Now().Add(-2 * CacheTTL)
	os.Chtimes(files[0], old, old)
	fail.Store(true)
	warned := false
	l.Warn = func(string, ...any) { warned = true }
	if _, err := l.Load(ctx); err != nil {
		t.Fatalf("stale fallback: %v", err)
	}
	if !warned || hits.Load() != 2 {
		t.Errorf("warned=%v downloads=%d", warned, hits.Load())
	}

	// Without a cache the download error comes back.
	l2 := &Loader{SpecURL: srv.URL + "/v1/openapi.json"}
	if _, err := l2.Load(ctx); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("err = %v", err)
	}
}
