// Package apicmd implements `pangolin api`: raw calls to a Pangolin
// server's integration API as the logged-in user (or with an API key), plus
// endpoint discovery from the OpenAPI spec the server publishes. It reaches
// the same operations as Pangolin's MCP server.
package apicmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/fosrl/cli/internal/openapi"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
)

type requestOpts struct {
	Org      string
	Method   string
	RawField []string
	Field    []string
	Headers  []string
	Input    string
	Include  bool
	Silent   bool
	NoHints  bool
	Verbose  bool
	ReadOnly bool
}

const apiLong = `Make a request to the Pangolin integration API and print the response.

<path> is an API path such as /org/{orgId}/sites; an /api/v1/integration or
/v1 prefix is optional. {orgId} is filled in from --org or the organization
selected with ` + "`pangolin select org`" + `. Other {placeholders} must be replaced
with real values.

Requests go to <server>/api/v1/integration on the server you logged in to
with ` + "`pangolin login`" + `, as you. They work in the organizations where you are
an admin, the same access Pangolin's MCP server gives an agent. Run
` + "`pangolin select account`" + ` to use another account. --read-only makes the
server refuse anything but GET.

To use an integration API key instead (no login needed), set
PANGOLIN_API_KEY=<id>.<secret>. The key goes to PANGOLIN_API_ENDPOINT if set
(a dashboard URL or a full integration API URL), else the server you are
logged in to, else Pangolin Cloud.

The method is GET unless -X is given. Pangolin uses PUT to create and POST to
update. With GET, -f/-F fields are sent as query parameters; with any other
method they are sent as a JSON body. --input sends a file (or stdin with -)
as the body as-is.

  -f key=value    adds a string field
  -F key=value    adds a typed field: true, false, null and numbers become
                  JSON values, and @file reads a file (@- reads stdin)
  key[sub]=value  nests a field in an object; key[]=value appends to an array

The response body is printed to stdout. A reply with HTTP status 400 or
above exits non-zero, and hints about the request are printed to stderr.

Finding endpoints (from the OpenAPI spec the server publishes at
/api/v1/integration/openapi.json, cached for an hour):

  pangolin api endpoints [terms...]   list endpoints, filtered by words or a path
  pangolin api describe METHOD PATH   parameters, body fields, response shape

Agents: run ` + "`pangolin api endpoints <word>`" + ` to find the endpoint, then
` + "`pangolin api describe`" + ` it before sending a body, rather than guessing field
names. Responses are JSON wrapped in {data, success, error, message, status}.`

const apiExample = `  # List sites in the selected organization
  pangolin api /org/{orgId}/sites

  # Query parameters on a GET
  pangolin api /org/{orgId}/sites -f pageSize=100 -F online=true

  # Find and inspect an endpoint before calling it
  pangolin api endpoints site create
  pangolin api describe PUT /org/{orgId}/site

  # Create a site with a JSON body from stdin
  pangolin api -X PUT /org/{orgId}/site --input - <<'EOF'
  {"name": "Office", "type": "newt"}
  EOF

  # Update with fields
  pangolin api -X POST /site/12 -f name="Office 2"

  # Only allow reads, e.g. for an agent that should look but not change
  pangolin api --read-only /org/{orgId}/resources`

// APICmd is `pangolin api`.
func APICmd() *cobra.Command {
	opts := requestOpts{}

	cmd := &cobra.Command{
		Use:     "api <path>",
		Short:   "Make a request to the Pangolin integration API",
		Long:    apiLong,
		Example: apiExample,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRequest(cmd, opts, args[0])
		},
	}

	cmd.Flags().StringVar(&opts.Org, "org", "", "Organization ID for {orgId} in the path (default: the selected organization)")
	cmd.Flags().StringVarP(&opts.Method, "method", "X", "GET", "HTTP method (Pangolin uses PUT to create and POST to update)")
	cmd.Flags().StringArrayVarP(&opts.RawField, "raw-field", "f", nil, "Add a string field `key=value` (repeatable)")
	cmd.Flags().StringArrayVarP(&opts.Field, "field", "F", nil, "Add a typed field `key=value`: true/false/null/numbers, @file or @- for stdin (repeatable)")
	cmd.Flags().StringArrayVarP(&opts.Headers, "header", "H", nil, "Add a request header `key:value` (repeatable)")
	cmd.Flags().StringVar(&opts.Input, "input", "", "Send the body from a `file` as-is (- for stdin); fields then go in the query string")
	cmd.Flags().BoolVarP(&opts.Include, "include", "i", false, "Print the HTTP status line and response headers before the body")
	cmd.Flags().BoolVar(&opts.Silent, "silent", false, "Do not print the response body")
	cmd.Flags().BoolVar(&opts.NoHints, "no-hints", false, "Do not look up hints in the API spec when a request fails")
	cmd.Flags().BoolVarP(&opts.Verbose, "verbose", "v", false, "Print the request line to stderr")
	cmd.Flags().BoolVar(&opts.ReadOnly, "read-only", false, "Have the server refuse anything but GET")

	cmd.AddCommand(endpointsCmd())
	cmd.AddCommand(describeCmd())

	return cmd
}

var placeholderRe = regexp.MustCompile(`\{[A-Za-z0-9_]+\}`)

// fillPath substitutes {orgId}/{org} and rejects any placeholder left over.
func fillPath(path, org string) (string, error) {
	var missingOrg bool
	path = placeholderRe.ReplaceAllStringFunc(path, func(m string) string {
		switch m {
		case "{orgId}", "{org}":
			if org == "" {
				missingOrg = true
				return m
			}
			return url.PathEscape(org)
		}
		return m
	})
	if missingOrg {
		return "", errors.New("the path has {orgId} but no organization is selected: pass --org or run `pangolin select org`")
	}
	if left := placeholderRe.FindAllString(path, -1); len(left) > 0 {
		return "", fmt.Errorf("replace %s in the path with real values", strings.Join(left, ", "))
	}
	return path, nil
}

// requestPath turns the <path> argument into the path under the
// integration API root, keeping any query string. A full URL must be on the
// server the request goes to.
func requestPath(arg, baseURL string) (string, error) {
	if strings.HasPrefix(arg, "http://") || strings.HasPrefix(arg, "https://") {
		rest, ok := strings.CutPrefix(arg, baseURL)
		if !ok || (rest != "" && rest[0] != '/' && rest[0] != '?') {
			return "", fmt.Errorf("%s is not on the integration API the request goes to (%s): pass a path such as /org/{orgId}/sites", arg, baseURL)
		}
		arg = rest
	}
	path, query, _ := strings.Cut(arg, "?")
	path = "/" + strings.Trim(path, "/")
	for _, prefix := range openapi.PathPrefixes {
		if path == prefix {
			path = "/"
			break
		}
		if rest, ok := strings.CutPrefix(path, prefix+"/"); ok {
			path = "/" + rest
			break
		}
	}
	if query != "" {
		path += "?" + query
	}
	return path, nil
}

func runRequest(cmd *cobra.Command, opts requestOpts, pathArg string) error {
	ctx := cmd.Context()
	stdout, stderr := cmd.OutOrStdout(), cmd.ErrOrStderr()

	method := strings.ToUpper(strings.TrimSpace(opts.Method))
	switch method {
	case "GET", "PUT", "POST", "PATCH", "DELETE", "HEAD":
	default:
		return fmt.Errorf("unsupported method %q", opts.Method)
	}

	sess, err := currentSession(ctx)
	if err != nil {
		return err
	}

	org := opts.Org
	if org == "" {
		org = sess.orgID
	}
	path, err := requestPath(pathArg, sess.baseURL)
	if err != nil {
		return err
	}
	if path, err = fillPath(path, org); err != nil {
		return err
	}

	var fields []field
	for _, f := range opts.RawField {
		fields = append(fields, field{raw: f})
	}
	for _, f := range opts.Field {
		fields = append(fields, field{raw: f, typed: true})
	}
	values, err := parseFields(fields, cmd.InOrStdin())
	if err != nil {
		return err
	}

	u, err := url.Parse(sess.baseURL + path)
	if err != nil {
		return fmt.Errorf("invalid path: %w", err)
	}

	var body io.Reader
	hasBody := false
	switch {
	case opts.Input != "":
		if method == "GET" || method == "HEAD" {
			return errors.New("--input sends a request body: pass -X PUT (create), -X POST (update) or another method")
		}
		data, err := readInput(opts.Input, cmd.InOrStdin())
		if err != nil {
			return err
		}
		body, hasBody = bytes.NewReader(data), true
		q := u.Query()
		addQuery(q, values)
		u.RawQuery = q.Encode()
	case method == "GET" || method == "HEAD":
		q := u.Query()
		addQuery(q, values)
		u.RawQuery = q.Encode()
	default:
		if len(values) > 0 {
			obj, err := buildBody(values)
			if err != nil {
				return err
			}
			data, err := json.Marshal(obj)
			if err != nil {
				return err
			}
			body, hasBody = bytes.NewReader(data), true
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent())
	sess.apply(req, opts.ReadOnly)
	if hasBody {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, h := range opts.Headers {
		name, value, ok := strings.Cut(h, ":")
		if !ok {
			return fmt.Errorf("header %q: expected key:value", h)
		}
		req.Header.Set(strings.TrimSpace(name), strings.TrimSpace(value))
	}

	if opts.Verbose {
		fmt.Fprintf(stderr, "%s %s\n", method, u.String())
	}

	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	if opts.Include {
		writeHeaders(stdout, resp)
	}
	if !opts.Silent && len(respBody) > 0 {
		writeBody(stdout, respBody)
	}

	if resp.StatusCode < 400 {
		return nil
	}

	message := errorMessage(respBody)
	if !opts.NoHints {
		writeHints(ctx, stderr, sess, method, path, resp.StatusCode, message)
	}
	if message != "" {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, message)
	}
	return fmt.Errorf("HTTP %d", resp.StatusCode)
}

func readInput(name string, stdin io.Reader) ([]byte, error) {
	if name == "-" {
		return io.ReadAll(stdin)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("failed to read --input: %w", err)
	}
	return data, nil
}

func writeHeaders(w io.Writer, resp *http.Response) {
	fmt.Fprintf(w, "%s %s\n", resp.Proto, resp.Status)
	names := make([]string, 0, len(resp.Header))
	for name := range resp.Header {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, v := range resp.Header[name] {
			fmt.Fprintf(w, "%s: %s\n", name, v)
		}
	}
	fmt.Fprintln(w)
}

// writeBody prints the body, indenting JSON when writing to a terminal.
func writeBody(w io.Writer, body []byte) {
	if f, ok := w.(*os.File); ok && isatty.IsTerminal(f.Fd()) && json.Valid(body) {
		var buf bytes.Buffer
		if json.Indent(&buf, body, "", "  ") == nil {
			body = buf.Bytes()
		}
	}
	w.Write(body)
	if len(body) > 0 && body[len(body)-1] != '\n' {
		fmt.Fprintln(w)
	}
}

// errorMessage pulls the reason out of a Pangolin error reply: "message",
// or "error" when it is a string (the CSRF check replies that way).
func errorMessage(body []byte) string {
	var reply struct {
		Message string `json:"message"`
		Error   any    `json:"error"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return ""
	}
	if m := strings.TrimSpace(reply.Message); m != "" {
		return m
	}
	if e, ok := reply.Error.(string); ok {
		return strings.TrimSpace(e)
	}
	return ""
}

// writeHints explains a failed request: who the call ran as for 401 and
// 403, and for 400 and 404 what the spec says about the path.
func writeHints(ctx context.Context, w io.Writer, sess *session, method, path string, status int, message string) {
	switch status {
	case http.StatusUnauthorized:
		if sess.apiKey {
			fmt.Fprintf(w, "hint: the server didn't accept %s. Check the key, and that %s (%s) is the server it belongs to.\n", envAPIKey, envEndpoint, sess.baseURL)
		} else {
			fmt.Fprintln(w, "hint: your session has expired or was signed out: run `pangolin login`. If it persists, the server may be too old to accept CLI logins on its integration API; update it or set "+envAPIKey+".")
		}
		return
	case http.StatusForbidden:
		switch {
		case strings.Contains(message, "read-only"):
		case sess.apiKey:
			fmt.Fprintln(w, "hint: this API key has no access to that organization, or lacks the permission for this endpoint.")
		default:
			fmt.Fprintln(w, "hint: `pangolin api` works only in organizations where you are an admin, and the organization's security policies (two-factor, session length, password age) must allow your login.")
		}
		return
	case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
	default:
		return
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	spec, err := specLoader(sess.baseURL, false, nil).Load(ctx)
	if err != nil {
		if status == http.StatusNotFound {
			fmt.Fprintf(w, "hint: %s has no API spec either, so the server is probably older than Pangolin 1.29, the first to serve the integration API there.\n", sess.baseURL)
		}
		return
	}

	op, template := spec.Resolve(method, path)
	switch {
	case template == "" && status == http.StatusNotFound:
		fmt.Fprintf(w, "hint: no documented endpoint matches %s. Search with `pangolin api endpoints <word>`.\n", openapi.NormalizePath(path))
	case template != "" && op == nil && status == http.StatusNotFound:
		fmt.Fprintf(w, "hint: %s takes %s, not %s. See `pangolin api describe %s`.\n", template, strings.Join(spec.MethodsFor(template), ", "), method, template)
	case op != nil && status != http.StatusNotFound:
		fmt.Fprintf(w, "hint: see the fields %s %s takes with `pangolin api describe %s %s`.\n", method, template, method, template)
	case op != nil && message == "":
		fmt.Fprintf(w, "hint: this is %s %s; check that the IDs in the path exist.\n", method, template)
	}
}
