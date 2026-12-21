## pangolin api endpoints

List API endpoints, optionally filtered

### Synopsis

List the documented endpoints of the Pangolin API on the server you are
logged in to, read from the OpenAPI spec it publishes.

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
      --deprecated   Include deprecated endpoints
  -h, --help         help for endpoints
      --refresh      Download the API spec again instead of using the cached copy
      --tag string   Only list endpoints with this tag (e.g. Site, "Public Resource")
```

### SEE ALSO

* [pangolin api](pangolin_api.md)	 - Make a request to the Pangolin API as the logged-in user

