package apicmd

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/fosrl/cli/internal/config"
	"github.com/fosrl/cli/internal/openapi"
	"github.com/fosrl/cli/internal/version"
)

const (
	envAPIKey   = "PANGOLIN_API_KEY"
	envEndpoint = "PANGOLIN_API_ENDPOINT"

	cloudDashboardHost = "app.pangolin.net"
	cloudAPIEndpoint   = "https://api.pangolin.net"
)

// connOpts are the flags every `pangolin api` command shares.
type connOpts struct {
	Endpoint string
	APIKey   string
	Org      string
}

func userAgent() string {
	return "pangolin-cli-" + version.Version
}

// resolveEndpoint picks the integration API URL: --endpoint, then
// PANGOLIN_API_ENDPOINT, then the api_endpoint config key, then Pangolin
// Cloud's when the logged-in account is on Pangolin Cloud (or there is none).
func resolveEndpoint(ctx context.Context, opts connOpts) (string, error) {
	if opts.Endpoint != "" {
		return config.NormalizeAPIEndpoint(opts.Endpoint)
	}
	if env := os.Getenv(envEndpoint); env != "" {
		return config.NormalizeAPIEndpoint(env)
	}
	if cfg, ok := config.LookupConfig(ctx); ok && cfg.APIEndpoint != "" {
		return config.NormalizeAPIEndpoint(cfg.APIEndpoint)
	}

	host := activeAccountHost(ctx)
	if host == "" || hostname(host) == cloudDashboardHost {
		return cloudAPIEndpoint, nil
	}
	return "", fmt.Errorf("don't know the integration API URL for %s: pass --endpoint, set %s, or save it with `pangolin config set api_endpoint https://api.example.com`", host, envEndpoint)
}

func activeAccountHost(ctx context.Context) string {
	store, ok := config.LookupAccountStore(ctx)
	if !ok || store == nil {
		return ""
	}
	acct, err := store.ActiveAccount()
	if err != nil || acct == nil {
		return ""
	}
	return acct.Host
}

func activeOrgID(ctx context.Context) string {
	store, ok := config.LookupAccountStore(ctx)
	if !ok || store == nil {
		return ""
	}
	acct, err := store.ActiveAccount()
	if err != nil || acct == nil {
		return ""
	}
	return acct.OrgID
}

func hostname(raw string) string {
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Hostname()
}

func resolveAPIKey(opts connOpts) (string, error) {
	key := opts.APIKey
	if key == "" {
		key = os.Getenv(envAPIKey)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", fmt.Errorf("an integration API key is required: pass --api-key or set %s (create one in the dashboard under API Keys; it looks like <id>.<secret>)", envAPIKey)
	}
	return key, nil
}

func specLoader(endpoint string, refresh bool, warn func(string, ...any)) *openapi.Loader {
	return &openapi.Loader{
		SpecURL:   endpoint + "/v1/openapi.json",
		CacheDir:  openapi.DefaultCacheDir(),
		Refresh:   refresh,
		UserAgent: userAgent(),
		Warn:      warn,
	}
}
