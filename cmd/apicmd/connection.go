package apicmd

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/fosrl/cli/internal/api"
	"github.com/fosrl/cli/internal/config"
	"github.com/fosrl/cli/internal/openapi"
	"github.com/fosrl/cli/internal/version"
)

const (
	envAPIKey   = "PANGOLIN_API_KEY"
	envEndpoint = "PANGOLIN_API_ENDPOINT"

	// integrationPath is where Pangolin 1.29 and newer serve the integration
	// API on the dashboard domain.
	integrationPath = "/api/v1/integration"
	// cloudIntegrationAPI is used with an API key when there is no login
	// and no PANGOLIN_API_ENDPOINT.
	cloudIntegrationAPI = "https://app.pangolin.net" + integrationPath

	// cliSessionPrefix marks the login session as the CLI's, which the
	// integration API accepts as the logged-in user (org admins only).
	cliSessionPrefix = "pcli_"
	// readOnlyHeader makes the server refuse anything but GET.
	readOnlyHeader = "X-Pangolin-Read-Only"
	sourceHeader   = "X-Pangolin-Source"
)

var errNotLoggedIn = fmt.Errorf("not logged in: run `pangolin login` first, or set %s to an integration API key", envAPIKey)

func userAgent() string {
	return "pangolin-cli-" + version.Version
}

// session is where and as whom `pangolin api` calls the integration API.
type session struct {
	// baseURL is the integration API root, e.g.
	// https://pangolin.example.com/api/v1/integration.
	baseURL string
	orgID   string
	// authorization is the Authorization header value.
	authorization string
	// apiKey is true when authenticating with PANGOLIN_API_KEY rather
	// than the login.
	apiKey bool
}

// apply sets authentication and the headers every call sends.
func (s *session) apply(req *http.Request, readOnly bool) {
	req.Header.Set("Authorization", s.authorization)
	req.Header.Set(sourceHeader, "cli")
	if readOnly {
		req.Header.Set(readOnlyHeader, "true")
	}
}

// currentSession uses PANGOLIN_API_KEY when it is set, and otherwise the
// account the CLI is logged in to.
func currentSession(ctx context.Context) (*session, error) {
	client, _ := api.ClientFromContext(ctx)
	acct := activeAccount(ctx)
	loggedIn := client != nil && acct != nil && acct.Host != "" && client.Session.HasSessionToken()
	orgID := ""
	if acct != nil {
		orgID = acct.OrgID
	}

	if key := strings.TrimSpace(os.Getenv(envAPIKey)); key != "" {
		base, err := apiKeyEndpoint(client, loggedIn)
		if err != nil {
			return nil, err
		}
		return &session{baseURL: base, orgID: orgID, authorization: "Bearer " + key, apiKey: true}, nil
	}

	if !loggedIn {
		return nil, errNotLoggedIn
	}
	return &session{
		baseURL:       integrationURL(client),
		orgID:         orgID,
		authorization: "Bearer " + cliSessionPrefix + client.Session.SessionToken,
	}, nil
}

func activeAccount(ctx context.Context) *config.Account {
	store, ok := config.LookupAccountStore(ctx)
	if !ok || store == nil {
		return nil
	}
	acct, err := store.ActiveAccount()
	if err != nil {
		return nil
	}
	return acct
}

// integrationURL is the integration API on the logged-in server.
func integrationURL(client *api.Client) string {
	// client.BaseURL is <host>/api/v1
	return strings.TrimSuffix(client.BaseURL, "/") + strings.TrimPrefix(integrationPath, "/api/v1")
}

// apiKeyEndpoint picks the integration API for an API key:
// PANGOLIN_API_ENDPOINT, then the logged-in server, then Pangolin Cloud.
func apiKeyEndpoint(client *api.Client, loggedIn bool) (string, error) {
	if env := strings.TrimSpace(os.Getenv(envEndpoint)); env != "" {
		return normalizeEndpoint(env)
	}
	if loggedIn {
		return integrationURL(client), nil
	}
	return cloudIntegrationAPI, nil
}

// normalizeEndpoint accepts a dashboard URL (https://pangolin.example.com,
// which gets /api/v1/integration) or a full integration API URL
// (https://api.example.com/v1).
func normalizeEndpoint(raw string) (string, error) {
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%s=%q is not a URL", envEndpoint, raw)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", fmt.Errorf("%s must be an http or https URL", envEndpoint)
	}
	u.RawQuery, u.Fragment = "", ""
	u.Path = strings.TrimSuffix(u.Path, "/")
	if u.Path == "" {
		u.Path = integrationPath
	}
	return u.String(), nil
}

func specLoader(baseURL string, refresh bool, warn func(string, ...any)) *openapi.Loader {
	return &openapi.Loader{
		SpecURL:   baseURL + "/openapi.json",
		CacheDir:  openapi.DefaultCacheDir(),
		Refresh:   refresh,
		UserAgent: userAgent(),
		Warn:      warn,
	}
}
