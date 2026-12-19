## pangolin api endpoints

List integration API endpoints, optionally filtered

### Synopsis

List the endpoints the server's integration API offers, read from the
OpenAPI spec it publishes (no API key needed).

Every term must match. A term starting with / matches endpoints whose path
it fits or starts with, so concrete IDs work (/site/12, /org/acme). Any other
term is matched, ignoring case, against the method, path, description and
tag. Deprecated endpoints are hidden unless --deprecated is given.

```
pangolin api endpoints [terms...] [flags]
```

### Examples

```
  pangolin api endpoints
  pangolin api endpoints site
  pangolin api endpoints put resource
  pangolin api endpoints /site/12
  pangolin api endpoints --tag "Private Resource"
```

### Options

```
      --deprecated        Include deprecated endpoints
      --endpoint string   Integration API URL, e.g. https://api.example.com (default: $PANGOLIN_API_ENDPOINT, the api_endpoint config key, or Pangolin Cloud)
  -h, --help              help for endpoints
      --refresh           Download the API spec again instead of using the cached copy
      --tag string        Only list endpoints with this tag (e.g. Site, "Public Resource")
```

### SEE ALSO

* [pangolin api](pangolin_api.md)	 - Make an authenticated request to the Pangolin integration API

