package apicmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/fosrl/cli/internal/api"
	"github.com/fosrl/cli/internal/config"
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
	const base = "https://app.example.com/api/v1/integration"
	cases := map[string]string{
		"org/acme/sites":                                     "/org/acme/sites",
		"/api/v1/integration/org/acme/sites":                 "/org/acme/sites",
		"/api/v1/org/acme/sites":                             "/org/acme/sites",
		"/v1/org/acme/sites":                                 "/org/acme/sites",
		"/api/v1/integration":                                "/",
		"/site/1?x=1":                                        "/site/1?x=1",
		"https://app.example.com/api/v1/integration/site/1":  "/site/1",
		"https://app.example.com/api/v1/integration?a=b":     "/?a=b",
		"https://app.example.com/api/v1/integration/site/1?": "/site/1",
	}
	for in, want := range cases {
		got, err := requestPath(in, base)
		if err != nil || got != want {
			t.Errorf("requestPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	// The session must never go to another host.
	for _, other := range []string{
		"https://evil.example.com/api/v1/integration/site/1",
		"https://app.example.com/api/v1/integrationevil/site/1",
		"https://app.example.com/api/v1/site/1",
		"http://app.example.com/api/v1/integration/site/1",
	} {
		if _, err := requestPath(other, base); err == nil {
			t.Errorf("requestPath(%q) should be refused", other)
		}
	}
}

const miniSpec = `{"openapi":"3.0.0","paths":{
  "/org/{orgId}/site": {"put": {"description": "Create a new site.", "tags": ["Site"], "responses": {}}},
  "/org/{orgId}/sites": {"get": {"description": "List sites.", "tags": ["Site"], "responses": {}}},
  "/site/{siteId}": {"get": {"description": "Get a site.", "tags": ["Site"], "responses": {}},
                     "post": {"description": "Update a site.", "tags": ["Site"], "responses": {}}}
}}`

type seenRequest struct {
	Method, Path, Query, Auth, Cookie, ReadOnly, Source, ContentType, Body string
}

// fakeServer answers /api/v1/integration/openapi.json with miniSpec, and
// every other request with the given status, recording it.
func fakeServer(t *testing.T, status int, reply string) (*httptest.Server, *[]seenRequest) {
	t.Helper()
	var seen []seenRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/integration/openapi.json" {
			w.Write([]byte(miniSpec))
			return
		}
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, seenRequest{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), r.Header.Get("Cookie"), r.Header.Get("X-Pangolin-Read-Only"), r.Header.Get("X-Pangolin-Source"), r.Header.Get("Content-Type"), string(body)})
		w.WriteHeader(status)
		w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

// loggedIn is a context logged in to host with org "acme" selected, as the
// root command sets it up.
func loggedIn(t *testing.T, host string) context.Context {
	t.Helper()
	client, err := api.InitClient(host, "session-token", "")
	if err != nil {
		t.Fatal(err)
	}
	store := &config.AccountStore{
		ActiveUserID: "u1",
		Accounts: map[string]config.Account{
			"u1": {UserID: "u1", Host: host, SessionToken: "session-token", OrgID: "acme"},
		},
	}
	ctx := api.WithAPIClient(context.Background(), client)
	return config.WithAccountStore(ctx, store)
}

func runAPI(t *testing.T, ctx context.Context, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if _, set := os.LookupEnv(envAPIKey); !set {
		t.Setenv(envAPIKey, "")
	}
	t.Setenv("HOME", t.TempDir())
	cmd := APICmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(args)
	cmd.SetContext(ctx)
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

func TestGetUsesSessionAndSendsFieldsAsQuery(t *testing.T) {
	srv, seen := fakeServer(t, 200, `{"data":{"sites":[]},"success":true,"error":false,"message":"ok","status":200}`)
	out, _, err := runAPI(t, loggedIn(t, srv.URL), "", "/org/{orgId}/sites", "-f", "pageSize=50", "-F", "online=true")
	if err != nil {
		t.Fatal(err)
	}
	if len(*seen) != 1 {
		t.Fatalf("requests: %+v", *seen)
	}
	r := (*seen)[0]
	if r.Method != "GET" || r.Path != "/api/v1/integration/org/acme/sites" || r.Query != "online=true&pageSize=50" || r.Body != "" {
		t.Errorf("request = %+v", r)
	}
	if r.Auth != "Bearer pcli_session-token" || r.Cookie != "" || r.Source != "cli" || r.ReadOnly != "" {
		t.Errorf("auth headers = %+v", r)
	}
	if !strings.Contains(out, `"sites":[]`) {
		t.Errorf("stdout = %q", out)
	}
}

func TestPutSendsFieldsAsJSON(t *testing.T) {
	srv, seen := fakeServer(t, 201, `{"data":{"siteId":1},"success":true,"error":false,"message":"","status":201}`)
	_, _, err := runAPI(t, loggedIn(t, srv.URL), "", "--org", "other",
		"-X", "put", "/api/v1/integration/org/{orgId}/site", "-f", "name=Office", "-f", "type=newt")
	if err != nil {
		t.Fatal(err)
	}
	r := (*seen)[0]
	if r.Method != "PUT" || r.Path != "/api/v1/integration/org/other/site" || r.ContentType != "application/json" || r.Body != `{"name":"Office","type":"newt"}` {
		t.Errorf("request = %+v", r)
	}
}

func TestReadOnlyAsksTheServer(t *testing.T) {
	srv, seen := fakeServer(t, 200, `{}`)
	if _, _, err := runAPI(t, loggedIn(t, srv.URL), "", "--read-only", "/site/3"); err != nil {
		t.Fatal(err)
	}
	if r := (*seen)[0]; r.ReadOnly != "true" {
		t.Errorf("read-only header = %q", r.ReadOnly)
	}
}

func TestAPIKey(t *testing.T) {
	srv, seen := fakeServer(t, 200, `{}`)
	t.Setenv(envAPIKey, "keyid.secret")

	// logged in: the key goes to the logged-in server, as itself
	if _, _, err := runAPI(t, loggedIn(t, srv.URL), "", "/site/3"); err != nil {
		t.Fatal(err)
	}
	if r := (*seen)[0]; r.Auth != "Bearer keyid.secret" || r.Path != "/api/v1/integration/site/3" {
		t.Errorf("request = %+v", r)
	}

	// no login: PANGOLIN_API_KEY with PANGOLIN_API_ENDPOINT
	t.Setenv(envEndpoint, srv.URL)
	if _, _, err := runAPI(t, context.Background(), "", "/site/4"); err != nil {
		t.Fatal(err)
	}
	if r := (*seen)[1]; r.Auth != "Bearer keyid.secret" || r.Path != "/api/v1/integration/site/4" {
		t.Errorf("request = %+v", r)
	}

	srv401, _ := fakeServer(t, 401, `{"message":"Invalid API key"}`)
	t.Setenv(envEndpoint, srv401.URL)
	_, stderr, _ := runAPI(t, context.Background(), "", "/site/4")
	if !strings.Contains(stderr, envAPIKey) || strings.Contains(stderr, "pangolin login") {
		t.Errorf("401 hint = %q", stderr)
	}
}

func TestNormalizeEndpoint(t *testing.T) {
	cases := map[string]string{
		"pangolin.example.com":                     "https://pangolin.example.com/api/v1/integration",
		"https://pangolin.example.com/":            "https://pangolin.example.com/api/v1/integration",
		"https://api.example.com/v1/":              "https://api.example.com/v1",
		"http://localhost:3000/api/v1/integration": "http://localhost:3000/api/v1/integration",
	}
	for in, want := range cases {
		if got, err := normalizeEndpoint(in); err != nil || got != want {
			t.Errorf("normalizeEndpoint(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := normalizeEndpoint("ftp://x"); err == nil {
		t.Error("ftp endpoint should fail")
	}
}

func TestInputSendsBodyAsIs(t *testing.T) {
	srv, seen := fakeServer(t, 200, `{"success":true}`)
	ctx := loggedIn(t, srv.URL)
	_, _, err := runAPI(t, ctx, `{"name":"x"}`, "-X", "POST", "/site/3", "--input", "-", "-f", "dryRun=1")
	if err != nil {
		t.Fatal(err)
	}
	r := (*seen)[0]
	if r.Body != `{"name":"x"}` || r.Query != "dryRun=1" {
		t.Errorf("request = %+v", r)
	}

	if _, _, err := runAPI(t, ctx, "{}", "/site/3", "--input", "-"); err == nil || !strings.Contains(err.Error(), "-X") {
		t.Errorf("--input with GET: %v", err)
	}
}

func TestErrorsExitNonZeroWithHints(t *testing.T) {
	srv400, _ := fakeServer(t, 400, `{"data":null,"success":false,"error":true,"message":"Invalid request body","status":400}`)
	ctx := loggedIn(t, srv400.URL)

	out, stderr, err := runAPI(t, ctx, "", "-X", "POST", "/site/3", "-f", "nmae=x")
	if err == nil || err.Error() != "HTTP 400: Invalid request body" {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(out, "Invalid request body") {
		t.Errorf("body not printed: %q", out)
	}
	if !strings.Contains(stderr, "pangolin api describe POST /site/{siteId}") {
		t.Errorf("no describe hint: %q", stderr)
	}

	// A path the spec doesn't know that the server answered with a 400 is
	// not blamed on the path.
	_, stderr, _ = runAPI(t, ctx, "", "-X", "POST", "/org/acme/undocumented")
	if strings.Contains(stderr, "hint:") {
		t.Errorf("hint for an undocumented path: %q", stderr)
	}

	srv404, _ := fakeServer(t, 404, `{"data":null,"success":false,"error":true,"message":"","status":404}`)
	ctx = loggedIn(t, srv404.URL)
	_, stderr, _ = runAPI(t, ctx, "", "-X", "DELETE", "/site/3")
	if !strings.Contains(stderr, "/site/{siteId} takes GET, POST, not DELETE") {
		t.Errorf("no method hint: %q", stderr)
	}
	_, stderr, _ = runAPI(t, ctx, "", "/sitez/3")
	if !strings.Contains(stderr, "no documented endpoint matches /sitez/3") {
		t.Errorf("no unknown-path hint: %q", stderr)
	}
	_, stderr, _ = runAPI(t, ctx, "", "--no-hints", "/sitez/3")
	if strings.Contains(stderr, "hint:") {
		t.Errorf("--no-hints still printed %q", stderr)
	}

	srv401, _ := fakeServer(t, 401, `{"data":null,"success":false,"error":true,"message":"Unauthorized","status":401}`)
	_, stderr, _ = runAPI(t, loggedIn(t, srv401.URL), "", "/org/{orgId}/sites")
	if !strings.Contains(stderr, "pangolin login") {
		t.Errorf("no login hint: %q", stderr)
	}

	srv403, _ := fakeServer(t, 403, `{"message":"Key does not have access to this organization"}`)
	_, stderr, _ = runAPI(t, loggedIn(t, srv403.URL), "", "/org/{orgId}/sites")
	if !strings.Contains(stderr, "admin") {
		t.Errorf("no admin hint: %q", stderr)
	}

	// Some replies carry a string "error" and no "message".
	srv403b, _ := fakeServer(t, 403, `{"error":"This request is read-only (--read-only)"}`)
	_, stderr, err = runAPI(t, loggedIn(t, srv403b.URL), "", "--read-only", "-X", "POST", "/site/3")
	if err == nil || err.Error() != "HTTP 403: This request is read-only (--read-only)" {
		t.Errorf("err = %v", err)
	}
	if strings.Contains(stderr, "hint:") {
		t.Errorf("hint for a read-only refusal: %q", stderr)
	}

	// A server older than 1.29 has no integration API on the dashboard.
	old := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(old.Close)
	_, stderr, _ = runAPI(t, loggedIn(t, old.URL), "", "/site/3")
	if !strings.Contains(stderr, "1.29") {
		t.Errorf("no old-server hint: %q", stderr)
	}
}

func TestNotLoggedIn(t *testing.T) {
	srv, seen := fakeServer(t, 200, `{}`)
	_ = srv
	for _, args := range [][]string{{"/site/1"}, {"endpoints"}, {"describe", "/site/1"}} {
		_, _, err := runAPI(t, context.Background(), "", args...)
		if err == nil || !strings.Contains(err.Error(), "pangolin login") {
			t.Errorf("%v: err = %v", args, err)
		}
	}
	if len(*seen) != 0 {
		t.Error("request sent without a session")
	}
}

func TestDescribeAndEndpoints(t *testing.T) {
	srv, _ := fakeServer(t, 200, `{}`)
	ctx := loggedIn(t, srv.URL)

	out, _, err := runAPI(t, ctx, "", "endpoints", "site")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PUT", "/org/{orgId}/site", "Create a new site.", "4 endpoint(s) on " + srv.URL + "/api/v1/integration"} {
		if !strings.Contains(out, want) {
			t.Errorf("endpoints output missing %q:\n%s", want, out)
		}
	}

	out, _, err = runAPI(t, ctx, "", "describe", "/api/v1/integration/site/7")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "GET /site/{siteId}") || !strings.Contains(out, "POST /site/{siteId}") {
		t.Errorf("describe without method should show every method:\n%s", out)
	}

	out, _, err = runAPI(t, ctx, "", "describe", "--json", "post", "/site/7")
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

	if _, _, err := runAPI(t, ctx, "", "describe", "PATCH", "/site/7"); err == nil || !strings.Contains(err.Error(), "takes GET, POST") {
		t.Errorf("wrong method: %v", err)
	}
}
