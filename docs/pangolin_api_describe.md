## pangolin api describe

Show an endpoint's parameters, body fields and response

### Synopsis

Show what an integration API endpoint takes and returns, read from the
OpenAPI spec the server publishes (no API key needed).

<path> may be the template from `pangolin api endpoints` (/site/{siteId})
or a concrete path (/site/12). Without METHOD, every method on the path is
described.

```
pangolin api describe [METHOD] <path> [flags]
```

### Examples

```
  pangolin api describe PUT /org/{orgId}/site
  pangolin api describe /site/12
  pangolin api describe post /resource/5 --json
```

### Options

```
      --endpoint string   Integration API URL, e.g. https://api.example.com (default: $PANGOLIN_API_ENDPOINT, the api_endpoint config key, or Pangolin Cloud)
  -h, --help              help for describe
      --json              Print the operation as JSON instead of text
      --refresh           Download the API spec again instead of using the cached copy
```

### SEE ALSO

* [pangolin api](pangolin_api.md)	 - Make an authenticated request to the Pangolin integration API

