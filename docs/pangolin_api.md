## pangolin api

Make an authenticated request to the Pangolin integration API

### Synopsis

Make an authenticated request to the Pangolin integration API and print the
response.

<path> is an integration API path such as /org/{orgId}/sites; the /v1 prefix
is optional. {orgId} is filled in from --org or the organization selected with
`pangolin select org`. Other {placeholders} must be replaced with real values.

The method is GET unless -X is given. Pangolin uses PUT to create and POST to
update. With GET, -f/-F fields are sent as query parameters; with any other
method they are sent as a JSON body. --input sends a file (or stdin with -)
as the body as-is.

  -f key=value    adds a string field
  -F key=value    adds a typed field: true, false, null and numbers become
                  JSON values, and @file reads a file (@- reads stdin)
  key[sub]=value  nests a field in an object; key[]=value appends to an array

Authentication: the integration API takes an API key, not your
`pangolin login` session. Pass --api-key or set PANGOLIN_API_KEY to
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

Agents: run `pangolin api endpoints <word>` to find the endpoint, then
`pangolin api describe` it before sending a body, rather than guessing field
names. Responses are JSON wrapped in {data, success, error, message, status}.

```
pangolin api <path> [flags]
```

### Examples

```
  # List sites in the selected organization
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
```

### Options

```
      --api-key string        Integration API key <id>.<secret> (default: $PANGOLIN_API_KEY)
      --endpoint string       Integration API URL, e.g. https://api.example.com (default: $PANGOLIN_API_ENDPOINT, the api_endpoint config key, or Pangolin Cloud)
  -F, --field key=value       Add a typed field key=value: true/false/null/numbers, @file or @- for stdin (repeatable)
  -H, --header key:value      Add a request header key:value (repeatable)
  -h, --help                  help for api
  -i, --include               Print the HTTP status line and response headers before the body
      --input file            Send the body from a file as-is (- for stdin); fields then go in the query string
  -X, --method string         HTTP method (Pangolin uses PUT to create and POST to update) (default "GET")
      --no-hints              Do not look up hints in the API spec when a request fails
      --org string            Organization ID for {orgId} in the path (default: the selected organization)
  -f, --raw-field key=value   Add a string field key=value (repeatable)
      --silent                Do not print the response body
  -v, --verbose               Print the request line to stderr
```

### SEE ALSO

* [pangolin](pangolin.md)	 - Pangolin CLI
* [pangolin api describe](pangolin_api_describe.md)	 - Show an endpoint's parameters, body fields and response
* [pangolin api endpoints](pangolin_api_endpoints.md)	 - List integration API endpoints, optionally filtered

