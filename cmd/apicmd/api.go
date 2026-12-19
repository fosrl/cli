// Package apicmd implements `pangolin api`: raw calls to a Pangolin
// server's integration API, plus endpoint discovery from the OpenAPI spec
// the server publishes.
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
	connOpts
	Method   string
	RawField []string
	Field    []string
	Headers  []string
	Input    string
	Include  bool
	Silent   bool
	NoHints  bool
	Verbose  bool
}

const apiLong = `Make an authenticated request to the Pangolin integration API and print the
response.

<path> is an integration API path such as /org/{orgId}/sites; the /v1 prefix
is optional. {orgId} is filled in from --org or the organization selected with
` + "`pangolin select org`" + `. Other {placeholders} must be replaced with real values.

The method is GET unless -X is given. Pangolin uses PUT to create and POST to
update. With GET, -f/-F fields are sent as query parameters; with any other
method they are sent as a JSON body. --input sends a file (or stdin with -)
as the body as-is.

  -f key=value    adds a string field
  -F key=value    adds a typed field: true, false, null and numbers become
                  JSON values, and @file reads a file (@- reads stdin)
  key[sub]=value  nests a field in an object; key[]=value appends to an array

Authentication: the integration API takes an API key, not your
` + "`pangolin login`" + ` session. Pass --api-key or set PANGOLIN_API_KEY to
<id>.<secret> (create one in the dashboard under API Keys).

Server: --endpoint, then PANGOLIN_API_ENDPOINT, then the api_endpoint config
key. Without any of those, Pangolin Cloud (https://api.pangolin.net) is used
when you are logged in to Pangolin Cloud or not logged in at all. Self-hosted
servers must enable the integration API and set one of the three.

The response body is printed to stdout. A reply with HTTP status 400 or
above exits non-zero, and hints about the request are printed to stderr.

Finding endpoints (no API key needed; the server's OpenAPI spec is fetched
and cached for an hour):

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
  pangolin api -X POST /site/12 -f name="Office 2"`

// APICmd is `pangolin api`.
func APICmd() *cobra.Command {
	opts := requestOpts{}

	cmd := &cobra.Command{
		Use:     "api <path>",
		Short:   "Make an authenticated request to the Pangolin integration API",
		Long:    apiLong,
		Example: apiExample,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRequest(cmd, opts, args[0])
		},
	}

	addConnFlags(cmd, &opts.connOpts)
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

	cmd.AddCommand(endpointsCmd())
	cmd.AddCommand(describeCmd())

	return cmd
}

func addConnFlags(cmd *cobra.Command, opts *connOpts) {
	cmd.Flags().StringVar(&opts.Endpoint, "endpoint", "", "Integration API URL, e.g. https://api.example.com (default: $"+envEndpoint+", the api_endpoint config key, or Pangolin Cloud)")
	cmd.Flags().StringVar(&opts.APIKey, "api-key", "", "Integration API key <id>.<secret> (default: $"+envAPIKey+")")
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

// requestPath turns the <path> argument into the path under /v1, keeping
// any query string.
func requestPath(arg, endpoint string) (string, error) {
	if strings.HasPrefix(arg, "http://") || strings.HasPrefix(arg, "https://") {
		rest, ok := strings.CutPrefix(arg, endpoint)
		if !ok {
			return "", fmt.Errorf("%s is not on the integration API at %s: pass a path such as /org/{orgId}/sites, or --endpoint", arg, endpoint)
		}
		arg = rest
	}
	path, query, _ := strings.Cut(arg, "?")
	path = "/" + strings.TrimLeft(path, "/")
	if path == "/v1" {
		path = "/"
	}
	path = strings.TrimPrefix(path, "/v1/")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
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

	endpoint, err := resolveEndpoint(ctx, opts.connOpts)
	if err != nil {
		return err
	}
	apiKey, err := resolveAPIKey(opts.connOpts)
	if err != nil {
		return err
	}

	org := opts.Org
	if org == "" {
		org = activeOrgID(ctx)
	}
	path, err := requestPath(pathArg, endpoint)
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

	u, err := url.Parse(endpoint + "/v1" + path)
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
	req.Header.Set("Authorization", "Bearer "+apiKey)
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
		writeHints(ctx, stderr, endpoint, method, path, resp.StatusCode, message)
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

// errorMessage pulls "message" out of a Pangolin error reply.
func errorMessage(body []byte) string {
	var reply struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &reply) == nil {
		return strings.TrimSpace(reply.Message)
	}
	return ""
}

// writeHints explains a failed request using the spec: whether the path
// exists, which methods it takes and which command describes it.
func writeHints(ctx context.Context, w io.Writer, endpoint, method, path string, status int, message string) {
	switch status {
	case http.StatusUnauthorized:
		fmt.Fprintf(w, "hint: the API key was not accepted. Check %s (or --api-key) is <id>.<secret> and was created on %s.\n", envAPIKey, endpoint)
		return
	case http.StatusForbidden:
		fmt.Fprintln(w, "hint: the API key does not have permission for this. Organization API keys only get the actions ticked when they were created, and only for their own organization; some endpoints need a root API key.")
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	spec, err := specLoader(endpoint, false, nil).Load(ctx)
	if err != nil {
		return
	}

	op, template := spec.Resolve(method, path)
	switch {
	case template == "":
		fmt.Fprintf(w, "hint: no integration API endpoint matches %s. Search with `pangolin api endpoints <word>`.\n", openapi.NormalizePath(path))
	case op == nil:
		fmt.Fprintf(w, "hint: %s takes %s, not %s. See `pangolin api describe %s`.\n", template, strings.Join(spec.MethodsFor(template), ", "), method, template)
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		fmt.Fprintf(w, "hint: see the fields %s %s takes with `pangolin api describe %s %s`.\n", method, template, method, template)
	case status == http.StatusNotFound && message == "":
		fmt.Fprintf(w, "hint: this is %s %s; check that the IDs in the path exist.\n", method, template)
	}
}
