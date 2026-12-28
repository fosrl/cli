package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	olmdns "github.com/fosrl/olm/dns"
)

// configHome points the config directory at a temporary home and returns the
// config file path.
func configHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SUDO_USER", "")
	dir := filepath.Join(home, ".config", "pangolin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "config.json")
}

var routedDomains = []olmdns.MatchDomain{
	{Domain: "*.proxy.internal"},
	{Domain: "*.corp.internal", Servers: []string{"10.0.0.53"}, Tunnel: boolPtr(true)},
}

func TestConfigFileReadsStringsAndObjects(t *testing.T) {
	path := configHome(t)
	data := `{
  "up": {"match_domains_dns": ["*.proxy.internal", {"domain": "*.corp.internal", "servers": ["10.0.0.53"], "tunnel": true}]},
  "orgs": {"acme": {"match_domains_dns": ["*.acme.internal"]}}
}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Up.MatchDomains, routedDomains) {
		t.Errorf("up: got %+v, want %+v", cfg.Up.MatchDomains, routedDomains)
	}
	want := olmdns.MatchDomainsFromStrings([]string{"*.acme.internal"})
	if got := cfg.Orgs["acme"].MatchDomains; !reflect.DeepEqual(got, want) {
		t.Errorf("org: got %+v, want %+v", got, want)
	}
}

func TestConfigSetMatchDomainsRoundTrips(t *testing.T) {
	configHome(t)
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	const value = `[{"domain":"*.corp.internal","servers":["10.0.0.53"],"tunnel":true},"*.proxy.internal"]`
	if err := cfg.SetKey("up.match_domains_dns", value); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetOrgKey("acme", "up.match_domains_dns", "*.a.internal, *.b.internal"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := loaded.GetKey("up.match_domains_dns"); err != nil || got != value {
		t.Errorf("GetKey = %q, %v; want %q", got, err, value)
	}
	if got, err := loaded.GetOrgKey("acme", "up.match_domains_dns"); err != nil || got != "*.a.internal,*.b.internal" {
		t.Errorf("GetOrgKey = %q, %v", got, err)
	}

	if err := loaded.SetKey("up.match_domains_dns", "[not json"); err == nil {
		t.Error("invalid JSON was accepted")
	}
}

func TestMatchDomainsFromEnvironment(t *testing.T) {
	configHome(t)
	t.Setenv("PANGOLIN_CLI_UP_MATCH_DOMAINS_DNS", `["*.proxy.internal",{"domain":"*.corp.internal","servers":["10.0.0.53"],"tunnel":true}]`)
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Up.MatchDomains, routedDomains) {
		t.Errorf("JSON: got %+v, want %+v", cfg.Up.MatchDomains, routedDomains)
	}

	t.Setenv("PANGOLIN_CLI_UP_MATCH_DOMAINS_DNS", "*.a.internal,*.b.internal")
	if cfg, err = LoadConfig(); err != nil {
		t.Fatal(err)
	}
	if want := olmdns.MatchDomainsFromStrings([]string{"*.a.internal", "*.b.internal"}); !reflect.DeepEqual(cfg.Up.MatchDomains, want) {
		t.Errorf("comma-separated: got %+v, want %+v", cfg.Up.MatchDomains, want)
	}
}

func TestServerMatchDomainRoutes(t *testing.T) {
	configHome(t)
	store, err := LoadAccountStore(nil)
	if err != nil {
		t.Fatal(err)
	}
	account := Account{UserID: "u1", SessionToken: "t"}
	account.SetServerSettings("my-org", &ClientSettings{
		MatchDomains:      []string{"*.proxy.internal", "*.corp.internal"},
		MatchDomainRoutes: routedDomains,
	})
	store.ActiveUserID = "u1"
	store.Accounts["u1"] = account
	if err := store.Save(); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadAccountStore(nil)
	if err != nil {
		t.Fatal(err)
	}
	active, err := loaded.ActiveAccount()
	if err != nil {
		t.Fatal(err)
	}
	settings := active.ServerSettings("my-org")
	if got := settings.ManagedMatchDomains(); !reflect.DeepEqual(got, routedDomains) {
		t.Errorf("routes didn't round trip: got %+v", got)
	}
	if !settings.ManagesKey("up.match_domains_dns") {
		t.Error("server should manage up.match_domains_dns")
	}

	// A server that predates matchDomainRoutes only sends the patterns.
	older := &ClientSettings{MatchDomains: []string{"*.proxy.internal"}}
	if got, want := older.ManagedMatchDomains(), olmdns.MatchDomainsFromStrings([]string{"*.proxy.internal"}); !reflect.DeepEqual(got, want) {
		t.Errorf("older server: got %+v, want %+v", got, want)
	}
}

func TestFormatMatchDomains(t *testing.T) {
	if got := FormatMatchDomains(olmdns.MatchDomainsFromStrings([]string{"*.a", "*.b"})); got != "*.a,*.b" {
		t.Errorf("plain: got %q", got)
	}
	const want = `["*.proxy.internal",{"domain":"*.corp.internal","servers":["10.0.0.53"],"tunnel":true}]`
	if got := FormatMatchDomains(routedDomains); got != want {
		t.Errorf("routed: got %q, want %q", got, want)
	}
}
