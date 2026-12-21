package apicmd

import (
	"context"
	"errors"
	"strings"

	"github.com/fosrl/cli/internal/api"
	"github.com/fosrl/cli/internal/config"
	"github.com/fosrl/cli/internal/openapi"
	"github.com/fosrl/cli/internal/version"
)

var errNotLoggedIn = errors.New("not logged in: run `pangolin login` first")

func userAgent() string {
	return "pangolin-cli-" + version.Version
}

// session is the logged-in account's API client and selected org.
type session struct {
	client *api.Client
	// baseURL is the API root, https://<host>/api/v1.
	baseURL string
	orgID   string
}

// currentSession returns the account the CLI is logged in to.
func currentSession(ctx context.Context) (*session, error) {
	client, ok := api.ClientFromContext(ctx)
	if !ok || client == nil {
		return nil, errNotLoggedIn
	}
	store, ok := config.LookupAccountStore(ctx)
	if !ok || store == nil {
		return nil, errNotLoggedIn
	}
	acct, err := store.ActiveAccount()
	if err != nil || acct == nil || acct.Host == "" || !client.Session.HasSessionToken() {
		return nil, errNotLoggedIn
	}
	return &session{
		client:  client,
		baseURL: strings.TrimSuffix(client.BaseURL, "/"),
		orgID:   acct.OrgID,
	}, nil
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
