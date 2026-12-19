package apicmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestParseKey(t *testing.T) {
	cases := map[string][]string{
		"name":         {"name"},
		"a[b]":         {"a", "b"},
		"a[b][c]":      {"a", "b", "c"},
		"tags[]":       {"tags", ""},
		"a[b][]":       {"a", "b", ""},
		"labels[name]": {"labels", "name"},
	}
	for in, want := range cases {
		got, err := parseKey(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("parseKey(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "[a]", "a[b", "a[][b]", "a]b"} {
		if _, err := parseKey(bad); err == nil {
			t.Errorf("parseKey(%q) should fail", bad)
		}
	}
}

func TestBuildBodyFromFields(t *testing.T) {
	values, err := parseFields([]field{
		{raw: "name=Office"},
		{raw: "port=443", typed: true},
		{raw: "enabled=true", typed: true},
		{raw: "note=null", typed: true},
		{raw: "ratio=0.5", typed: true},
		{raw: "id=007"}, // -f keeps strings as written
		{raw: "target[ip]=10.0.0.1"},
		{raw: "target[port]=80", typed: true},
		{raw: "tags[]=a"},
		{raw: "tags[]=b"},
		{raw: "body=@-", typed: true},
	}, strings.NewReader("from stdin"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := buildBody(values)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(body)
	want := `{"body":"from stdin","enabled":true,"id":"007","name":"Office","note":null,"port":443,"ratio":0.5,"tags":["a","b"],"target":{"ip":"10.0.0.1","port":80}}`
	if string(got) != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}

	if _, err := parseFields([]field{{raw: "novalue"}}, nil); err == nil {
		t.Error("field without = should fail")
	}
	clash, _ := parseFields([]field{{raw: "a=1"}, {raw: "a[b]=2"}}, nil)
	if _, err := buildBody(clash); err == nil {
		t.Error("object over a string should fail")
	}
}

func TestFillPath(t *testing.T) {
	got, err := fillPath("/org/{orgId}/sites", "acme corp")
	if err != nil || got != "/org/acme%20corp/sites" {
		t.Errorf("fillPath = %q, %v", got, err)
	}
	if _, err := fillPath("/org/{orgId}/sites", ""); err == nil || !strings.Contains(err.Error(), "--org") {
		t.Errorf("missing org: %v", err)
	}
	if _, err := fillPath("/site/{siteId}", "acme"); err == nil || !strings.Contains(err.Error(), "{siteId}") {
		t.Errorf("left-over placeholder: %v", err)
	}
}

func TestRequestPath(t *testing.T) {
	cases := map[string]string{
		"org/acme/sites":                       "/org/acme/sites",
		"/v1/org/acme/sites":                   "/org/acme/sites",
		"/site/1?x=1":                          "/site/1?x=1",
		"https://api.example.com/v1/site/1":    "/site/1",
		"https://api.example.com/v1/site/1?a=": "/site/1?a=",
	}
	for in, want := range cases {
		got, err := requestPath(in, "https://api.example.com")
		if err != nil || got != want {
			t.Errorf("requestPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := requestPath("https://evil.example.com/v1/site/1", "https://api.example.com"); err == nil {
		t.Error("a URL on another host must be refused so the key is not sent there")
	}
}

const miniSpec = `{"openapi":"3.0.0","paths":{
  "/org/{orgId}/site": {"put": {"description": "Create a new site.", "tags": ["Site"], "responses": {}}},
  "/org/{orgId}/sites": {"get": {"description": "List sites.", "tags": ["Site"], "responses": {}}},
  "/site/{siteId}": {"get": {"description": "Get a site.", "tags": ["Site"], "responses": {}},
                     "post": {"description": "Update a site.", "tags": ["Site"], "responses": {}}}
}}`

type seenRequest struct {
	Method, Path, Query, Auth, ContentType, Body string
}

// fakeServer answers /v1/openapi.json with miniSpec, and every other
// request with the given status, recording it.
func fakeServer(t *testing.T, status int, reply string) (*httptest.Server, *[]seenRequest) {
	t.Helper()
	var seen []seenRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/openapi.json" {
			w.Write([]byte(miniSpec))
			return
		}
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, seenRequest{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(body)})
		w.WriteHeader(status)
		w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func runAPI(t *testing.T, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv(envAPIKey, "")
	t.Setenv(envEndpoint, "")
	cmd := APICmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	cmd.SetContext(context.Background())
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

func TestGetSendsFieldsAsQuery(t *testing.T) {
	srv, seen := fakeServer(t, 200, `{"data":{"sites":[]},"success":true,"error":false,"message":"ok","status":200}`)
	out, _, err := runAPI(t, "", "--endpoint", srv.URL+"/v1/", "--api-key", "id.secret",
		"--org", "acme", "/org/{orgId}/sites", "-f", "pageSize=50", "-F", "online=true")
	if err != nil {
		t.Fatal(err)
	}
	if len(*seen) != 1 {
		t.Fatalf("requests: %+v", *seen)
	}
	r := (*seen)[0]
	if r.Method != "GET" || r.Path != "/v1/org/acme/sites" || r.Query != "online=true&pageSize=50" || r.Auth != "Bearer id.secret" || r.Body != "" {
		t.Errorf("request = %+v", r)
	}
	if !strings.Contains(out, `"sites":[]`) {
		t.Errorf("stdout = %q", out)
	}
}

func TestPutSendsFieldsAsJSON(t *testing.T) {
	srv, seen := fakeServer(t, 201, `{"data":{"siteId":1},"success":true,"error":false,"message":"","status":201}`)
	t.Setenv(envAPIKey, "id.secret")
	_, _, err := runAPI(t, "", "--endpoint", srv.URL, "--api-key", "id.secret", "--org", "acme",
		"-X", "put", "/org/{orgId}/site", "-f", "name=Office", "-f", "type=newt")
	if err != nil {
		t.Fatal(err)
	}
	r := (*seen)[0]
	if r.Method != "PUT" || r.ContentType != "application/json" || r.Body != `{"name":"Office","type":"newt"}` {
		t.Errorf("request = %+v", r)
	}
}

func TestInputSendsBodyAsIs(t *testing.T) {
	srv, seen := fakeServer(t, 200, `{"success":true}`)
	_, _, err := runAPI(t, `{"name":"x"}`, "--endpoint", srv.URL, "--api-key", "k",
		"-X", "POST", "/site/3", "--input", "-", "-f", "dryRun=1")
	if err != nil {
		t.Fatal(err)
	}
	r := (*seen)[0]
	if r.Body != `{"name":"x"}` || r.Query != "dryRun=1" {
		t.Errorf("request = %+v", r)
	}

	if _, _, err := runAPI(t, "{}", "--endpoint", srv.URL, "--api-key", "k", "/site/3", "--input", "-"); err == nil || !strings.Contains(err.Error(), "-X") {
		t.Errorf("--input with GET: %v", err)
	}
}

func TestErrorsExitNonZeroWithHints(t *testing.T) {
	srv, _ := fakeServer(t, 400, `{"data":null,"success":false,"error":true,"message":"Invalid request body","status":400}`)

	out, stderr, err := runAPI(t, "", "--endpoint", srv.URL, "--api-key", "k", "-X", "POST", "/site/3", "-f", "nmae=x")
	if err == nil || err.Error() != "HTTP 400: Invalid request body" {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(out, "Invalid request body") {
		t.Errorf("body not printed: %q", out)
	}
	if !strings.Contains(stderr, "pangolin api describe POST /site/{siteId}") {
		t.Errorf("no describe hint: %q", stderr)
	}

	_, stderr, _ = runAPI(t, "", "--endpoint", srv.URL, "--api-key", "k", "-X", "DELETE", "/site/3")
	if !strings.Contains(stderr, "/site/{siteId} takes GET, POST, not DELETE") {
		t.Errorf("no method hint: %q", stderr)
	}

	_, stderr, _ = runAPI(t, "", "--endpoint", srv.URL, "--api-key", "k", "/sitez/3")
	if !strings.Contains(stderr, "no integration API endpoint matches /sitez/3") {
		t.Errorf("no unknown-path hint: %q", stderr)
	}

	_, stderr, _ = runAPI(t, "", "--endpoint", srv.URL, "--api-key", "k", "--no-hints", "/sitez/3")
	if strings.Contains(stderr, "hint:") {
		t.Errorf("--no-hints still printed %q", stderr)
	}
}

func TestAPIKeyRequired(t *testing.T) {
	srv, seen := fakeServer(t, 200, `{}`)
	_, _, err := runAPI(t, "", "--endpoint", srv.URL, "/site/1")
	if err == nil || !strings.Contains(err.Error(), envAPIKey) {
		t.Errorf("err = %v", err)
	}
	if len(*seen) != 0 {
		t.Error("request sent without a key")
	}
}

func TestDescribeAndEndpointsNeedNoKey(t *testing.T) {
	srv, _ := fakeServer(t, 200, `{}`)

	out, _, err := runAPI(t, "", "endpoints", "--endpoint", srv.URL, "site")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PUT", "/org/{orgId}/site", "Create a new site.", "4 endpoint(s)"} {
		if !strings.Contains(out, want) {
			t.Errorf("endpoints output missing %q:\n%s", want, out)
		}
	}

	out, _, err = runAPI(t, "", "describe", "--endpoint", srv.URL, "/site/7")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "GET /site/{siteId}") || !strings.Contains(out, "POST /site/{siteId}") {
		t.Errorf("describe without method should show every method:\n%s", out)
	}

	out, _, err = runAPI(t, "", "describe", "--endpoint", srv.URL, "--json", "post", "/site/7")
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Method    string         `json:"method"`
		Path      string         `json:"path"`
		Operation map[string]any `json:"operation"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil || parsed.Method != "POST" || parsed.Operation["description"] != "Update a site." {
		t.Errorf("--json = %s (%v)", out, err)
	}

	if _, _, err := runAPI(t, "", "describe", "--endpoint", srv.URL, "PATCH", "/site/7"); err == nil || !strings.Contains(err.Error(), "takes GET, POST") {
		t.Errorf("wrong method: %v", err)
	}
}
