package client

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fosrl/cli/internal/api"
	"github.com/fosrl/cli/internal/companion"
	"github.com/fosrl/cli/internal/config"
	"github.com/fosrl/cli/internal/fingerprint"
	"github.com/fosrl/cli/internal/logger"
	"github.com/fosrl/cli/internal/olm"
	"github.com/fosrl/cli/internal/tui"
	"github.com/fosrl/cli/internal/utils"
	versionpkg "github.com/fosrl/cli/internal/version"
	newtLogger "github.com/fosrl/newt/logger"
	olmdns "github.com/fosrl/olm/dns"
	olmpkg "github.com/fosrl/olm/olm"
	"github.com/spf13/cobra"
)

const (
	defaultEnableAPI = true
	defaultAgent     = olm.AgentName
)

type ClientUpCmdOpts struct {
	ID            string
	Secret        string
	Endpoint      string
	OrgID         string
	MTU           int
	DNS           string
	InterfaceName string
	LogLevel      string
	HTTPAddr      string
	PingInterval  time.Duration
	PingTimeout   time.Duration
	Holepunch     bool
	TlsClientCert string
	Attached      bool
	Silent        bool
	OverrideDNS   bool
	TunnelDNS     bool
	UpstreamDNS   []string
	// MatchDomainsFlag holds the raw --match-domains values, each one
	// comma-separated patterns or a JSON array; PreRunE parses them into
	// MatchDomains.
	MatchDomainsFlag        []string
	MatchDomains            []olmdns.MatchDomain
	PreferLocalRoutes       bool
	ExitNodeTakesPrecedence bool
	DisableRelay            bool
	DisableJIT              bool
	SubnetRouter            bool
	ExitNode                string
	GatewaySiteIDs          []int

	GatewaySiteResourceID int
}

// validateDNSIP ensures the given DNS server string is a valid IP address.
// The input may be "ip" or "ip:port"; only the host part is validated.
func validateDNSIP(s, field string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	host := s
	if strings.Contains(s, ":") {
		var err error
		host, _, err = net.SplitHostPort(s)
		if err != nil {
			return fmt.Errorf("%s: invalid address %q: %w", field, s, err)
		}
	}
	if net.ParseIP(host) == nil {
		return fmt.Errorf("%s: must be a valid IP address, got %q", field, host)
	}
	return nil
}

func ClientUpCmd() *cobra.Command {
	opts := ClientUpCmdOpts{}

	cmd := &cobra.Command{
		Use:   "client",
		Short: "Start a client connection",
		Long: `Bring up a client tunneled connection.

On Windows, only machine clients are supported: --id, --secret, and
--endpoint must all be passed explicitly. Interactive login isn't
supported - use the desktop app for that. Without --attach, instead of a
background process this installs the same service 'pangolin service
install client' would, with the settings resolved for this run, tails its
logs, and removes the service again when you press Ctrl+C. --attach only
works under that service: olm creates its tunnel interface only inside a
Windows service.`,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			// Fall back to environment variables when the corresponding flag
			// wasn't explicitly set, so a systemd EnvironmentFile (see the
			// `service` subcommand) can supply machine-client credentials
			// without putting them on the command line, where they'd be
			// visible to any local user via `ps`.
			if !cmd.Flags().Changed("id") {
				if v := os.Getenv("PANGOLIN_CLIENT_ID"); v != "" {
					opts.ID = v
				}
			}
			if !cmd.Flags().Changed("secret") {
				if v := os.Getenv("PANGOLIN_CLIENT_SECRET"); v != "" {
					opts.Secret = v
				}
			}
			if !cmd.Flags().Changed("endpoint") {
				if v := os.Getenv("PANGOLIN_ENDPOINT"); v != "" {
					opts.Endpoint = v
				}
			}
			if !cmd.Flags().Changed("org") {
				if v := os.Getenv("PANGOLIN_ORG"); v != "" {
					opts.OrgID = v
				}
			}

			// Fall back to the same environment variables read by the
			// standalone olm client (see olm/config.go) for every other
			// flag not explicitly set on the command line. This lets an
			// EnvironmentFile written for the olm binary also configure
			// `pangolin up client` unchanged.
			if err := applyUpEnvOverrides(cmd); err != nil {
				return err
			}

			// `--id` and `--secret` must be specified together
			if (opts.ID == "") != (opts.Secret == "") {
				return errors.New("--id and --secret must be provided together")
			}

			// Windows only supports machine clients (explicit
			// --id/--secret/--endpoint). Interactively logging in
			// and letting this command manage keyring/account credentials
			// itself isn't implemented on Windows.
			if runtime.GOOS == "windows" && (opts.ID == "" || opts.Secret == "" || opts.Endpoint == "") {
				return errors.New("on Windows, --id, --secret, and --endpoint are required (only machine clients are supported, not interactive login)")
			}

			if opts.Attached && opts.Silent {
				return errors.New("--silent and --attach options conflict")
			}

			if cmd.Flags().Changed("match-domains") {
				opts.MatchDomains = nil
				for _, value := range opts.MatchDomainsFlag {
					entries, err := config.ParseMatchDomains(value)
					if err != nil {
						return fmt.Errorf("invalid --match-domains: %w", err)
					}
					opts.MatchDomains = append(opts.MatchDomains, entries...)
				}
			}

			cfg := config.ConfigFromContext(cmd.Context())
			applyUpDefaults(cmd, &opts, cfg)

			if err := validateDNSIP(opts.DNS, "netstack-dns"); err != nil {
				return err
			}
			for i, server := range opts.UpstreamDNS {
				if err := validateDNSIP(server, fmt.Sprintf("upstream-dns[%d]", i)); err != nil {
					return err
				}
			}

			return nil
		},
		Run: func(cmd *cobra.Command, args []string) {
			if err := clientUpMain(cmd, &opts, args); err != nil {
				os.Exit(1)
			}
		},
	}

	// Optional flags - if not provided, will use config or create new OLM
	cmd.Flags().StringVar(&opts.ID, "id", "", "Client ID (optional, will use user info if not provided)")
	cmd.Flags().StringVar(&opts.Secret, "secret", "", "Client secret (optional, will use user info if not provided)")

	// Optional flags
	cmd.Flags().StringVar(&opts.OrgID, "org", "", "Organization ID (default: selected organization if logged in)")
	cmd.Flags().StringVar(&opts.Endpoint, "endpoint", "", "Client endpoint (required if not logged in)")
	cmd.Flags().IntVar(&opts.MTU, "mtu", config.DefaultMTU, "Maximum transmission unit")
	cmd.Flags().StringVar(&opts.DNS, "netstack-dns", "", "DNS `server` to use for Netstack. This handles DNS resolution outside of the upstream servers.")
	cmd.Flags().StringVar(&opts.InterfaceName, "interface-name", "pangolin", "Interface `name`")
	cmd.Flags().StringVar(&opts.LogLevel, "log-level", "info", "Log level")
	cmd.Flags().StringVar(&opts.HTTPAddr, "http-addr", "", "HTTP address for API server")
	cmd.Flags().DurationVar(&opts.PingInterval, "ping-interval", 5*time.Second, "Ping `interval`")
	cmd.Flags().DurationVar(&opts.PingTimeout, "ping-timeout", 5*time.Second, "Ping `timeout`")
	cmd.Flags().BoolVar(&opts.Holepunch, "holepunch", true, "Enable holepunching")
	cmd.Flags().StringVar(&opts.TlsClientCert, "tls-client-cert", "", "TLS client certificate `path`")
	cmd.Flags().BoolVar(&opts.OverrideDNS, "override-dns", config.DefaultOverrideDNS, "When enabled, the client uses custom DNS servers to resolve internal resources and aliases. This overrides your system's default DNS settings. Queries that cannot be resolved as a Pangolin resource will be forwarded to your configured Upstream DNS Server.")
	cmd.Flags().BoolVar(&opts.TunnelDNS, "tunnel-dns", config.DefaultTunnelDNS, "When enabled, DNS queries are routed through the tunnel for remote resolution. To ensure queries are tunneled correctly, you must define the DNS server as a Pangolin resource and enter its address as an Upstream DNS Server.")
	cmd.Flags().StringSliceVar(&opts.UpstreamDNS, "upstream-dns", []string{}, "List of DNS servers to use for external DNS resolution if overriding system DNS")
	cmd.Flags().StringArrayVar(&opts.MatchDomainsFlag, "match-domains", nil, "Match and route names: the names Pangolin should look up, as comma-separated patterns (e.g. '*.corp.internal'). A name that doesn't match any of them skips Pangolin and goes to the system's DNS servers. Names are checked in order and the first match is used; * matches any characters, so '*.corp.internal' matches vpn.corp.internal but not corp.internal itself, and ? matches exactly one character, so 'host-0?.corp.internal' matches host-01.corp.internal but not host-10.corp.internal. To give a name its own DNS servers, pass a JSON array instead, e.g. '[{\"domain\":\"*.corp.internal\",\"servers\":[\"10.0.0.53\",\"10.0.0.54\"],\"tunnel\":true}]'. A name with no servers uses the upstream DNS servers. \"tunnel\": true sends lookups to the name's servers through the tunnel, so it needs at least one server, and those servers must be IPv4 addresses that a Pangolin resource covers; left out, the name follows --tunnel-dns (default: every name, or the value from config if set)")
	cmd.Flags().BoolVar(&opts.PreferLocalRoutes, "prefer-local-routes", config.DefaultPreferLocalRoutes, "Add tunnel routes with a high metric so overlapping local/connected routes take precedence (default false)")
	cmd.Flags().BoolVar(&opts.ExitNodeTakesPrecedence, "exit-node-takes-precedence", config.DefaultExitNodeTakesPrecedence, "Do not add routes or resolve aliases for individual resources, so all traffic is sent through the exit node instead of directly to resources (default false)")
	cmd.Flags().BoolVar(&opts.DisableRelay, "disable-relay", false, "Disable relay connections (default false)")
	cmd.Flags().BoolVar(&opts.DisableJIT, "disable-jit", false, "Connect to every site when the tunnel comes up instead of one at a time on first use. Use this for batch work across many sites; by default the server connects sites just in time once a client has more sites than the organization's limit (default false)")
	cmd.Flags().BoolVar(&opts.SubnetRouter, "subnet-router", false, "Enable this client to act as a subnet router: traffic forwarded from the local network is NATed to this client's own tunnel IP before going out over the tunnel. Linux only, requires CAP_NET_ADMIN. (default false)")
	cmd.Flags().StringVar(&opts.ExitNode, "exit-node", "", "Exit node `NICE-ID` to route all traffic through for this connection, overriding the exit node saved by 'pangolin select exit-node'. Requires being logged in")
	cmd.Flags().IntSliceVar(&opts.GatewaySiteIDs, "exit-node-site-ids", nil, "Site IDs to route all traffic through as an exit node (default: the exit node saved by 'pangolin select exit-node', if any). Requires --exit-node-resource-id")
	cmd.Flags().IntVar(&opts.GatewaySiteResourceID, "exit-node-resource-id", 0, "ID of the exit node resource the --exit-node-site-ids belong to, so changes to that resource are applied while connected")
	cmd.MarkFlagsMutuallyExclusive("exit-node", "exit-node-site-ids")
	cmd.MarkFlagsMutuallyExclusive("exit-node", "exit-node-resource-id")
	cmd.Flags().BoolVar(&opts.Attached, "attach", false, "Run in attached (foreground) mode, (default: detached (background) mode)")
	cmd.Flags().BoolVar(&opts.Silent, "silent", false, "Disable TUI and run silently when detached")

	return cmd
}

// olmEnvFlagOverrides maps the environment variables read by the standalone
// olm client (see olm/config.go's loadConfigFromEnv) to the corresponding
// `up client` flag name. --id/--secret/--endpoint/--org are handled
// separately above under the CLI's own PANGOLIN_CLIENT_ID/SECRET/ENDPOINT/ORG
// names, and --holepunch is handled separately below since it's inverted
// relative to olm's DISABLE_HOLEPUNCH.
var olmEnvFlagOverrides = []struct {
	env  string
	flag string
}{
	{"MTU", "mtu"},
	{"DNS", "netstack-dns"},
	{"UPSTREAM_DNS", "upstream-dns"},
	{"MATCH_DOMAINS_DNS", "match-domains"},
	{"LOG_LEVEL", "log-level"},
	{"INTERFACE", "interface-name"},
	{"HTTP_ADDR", "http-addr"},
	{"PING_INTERVAL", "ping-interval"},
	{"PING_TIMEOUT", "ping-timeout"},
	{"OVERRIDE_DNS", "override-dns"},
	{"TUNNEL_DNS", "tunnel-dns"},
	{"DISABLE_RELAY", "disable-relay"},
	{"DISABLE_JIT", "disable-jit"},
	{"PREFER_LOCAL_ROUTES", "prefer-local-routes"},
	{"DISABLE_ROUTES_AND_ALIASES", "exit-node-takes-precedence"},
	{"SUBNET_ROUTER", "subnet-router"},
}

// applyUpEnvOverrides falls back to environment variables - matching the
// names read by the standalone olm client - for any flag not explicitly set
// on the command line. Values are applied via cmd.Flags().Set rather than
// writing the opts field directly so that: (1) each value is parsed/validated
// the same way a CLI-provided value would be (int, duration, bool, comma-
// separated slice), and (2) the flag is marked Changed, so downstream logic
// that checks cmd.Flags().Changed(...) - including forwarding flags to the
// detached subprocess - treats an env-sourced value the same as an explicit
// flag.
func applyUpEnvOverrides(cmd *cobra.Command) error {
	for _, m := range olmEnvFlagOverrides {
		if cmd.Flags().Changed(m.flag) {
			continue
		}
		v, ok := os.LookupEnv(m.env)
		if !ok || v == "" {
			continue
		}
		if err := cmd.Flags().Set(m.flag, v); err != nil {
			return fmt.Errorf("invalid %s value %q: %w", m.env, v, err)
		}
	}

	// DISABLE_HOLEPUNCH is the inverse of --holepunch (default true).
	if !cmd.Flags().Changed("holepunch") {
		if v := os.Getenv("DISABLE_HOLEPUNCH"); v == "true" {
			if err := cmd.Flags().Set("holepunch", "false"); err != nil {
				return fmt.Errorf("invalid DISABLE_HOLEPUNCH value %q: %w", v, err)
			}
		}
	}

	return nil
}

// Precedence: flags > env vars > persisted config > built-in defaults.
func applyUpDefaults(cmd *cobra.Command, opts *ClientUpCmdOpts, cfg *config.Config) {
	if cfg == nil {
		return
	}

	if !cmd.Flags().Changed("tunnel-dns") && cfg.IsSet("up.tunnel_dns") {
		opts.TunnelDNS = cfg.GetBool("up.tunnel_dns")
	}
	if !cmd.Flags().Changed("override-dns") && cfg.IsSet("up.override_dns") {
		opts.OverrideDNS = cfg.GetBool("up.override_dns")
	}
	if !cmd.Flags().Changed("upstream-dns") && cfg.IsSet("up.upstream_dns") {
		opts.UpstreamDNS = cfg.GetStringSlice("up.upstream_dns")
	}
	if !cmd.Flags().Changed("prefer-local-routes") && cfg.IsSet("up.prefer_local_routes") {
		opts.PreferLocalRoutes = cfg.GetBool("up.prefer_local_routes")
	}
	if !cmd.Flags().Changed("exit-node-takes-precedence") && cfg.IsSet("up.exit_node_takes_precedence") {
		opts.ExitNodeTakesPrecedence = cfg.GetBool("up.exit_node_takes_precedence")
	}
	if !cmd.Flags().Changed("mtu") && cfg.Up.MTU != nil {
		opts.MTU = *cfg.Up.MTU
	}
}

// applyOrgConfig layers the org's entry in the config file over the global
// defaults applyUpDefaults applied. Explicit flags still win.
func applyOrgConfig(cmd *cobra.Command, opts *ClientUpCmdOpts, org config.OrgConfig) {
	if !cmd.Flags().Changed("tunnel-dns") && org.TunnelDNS != nil {
		opts.TunnelDNS = *org.TunnelDNS
	}
	if !cmd.Flags().Changed("override-dns") && org.OverrideDNS != nil {
		opts.OverrideDNS = *org.OverrideDNS
	}
	if !cmd.Flags().Changed("upstream-dns") && org.UpstreamDNS != nil {
		opts.UpstreamDNS = org.UpstreamDNS
	}
	if !cmd.Flags().Changed("match-domains") && org.MatchDomains != nil {
		opts.MatchDomains = org.MatchDomains
	}
	if !cmd.Flags().Changed("prefer-local-routes") && org.PreferLocalRoutes != nil {
		opts.PreferLocalRoutes = *org.PreferLocalRoutes
	}
	if !cmd.Flags().Changed("exit-node-takes-precedence") && org.ExitNodeTakesPrecedence != nil {
		opts.ExitNodeTakesPrecedence = *org.ExitNodeTakesPrecedence
	}
	if !cmd.Flags().Changed("mtu") && org.MTU != nil {
		opts.MTU = *org.MTU
	}
}

// applyServerSettings applies what the org's server manages, which beats
// everything else, flags included.
func applyServerSettings(cmd *cobra.Command, opts *ClientUpCmdOpts, settings *config.ClientSettings) {
	if settings == nil {
		return
	}

	warnIfIgnored := func(flag string) {
		if cmd.Flags().Changed(flag) {
			logger.Warning("Ignoring --%s: this setting is managed by your organization", flag)
		}
	}

	if settings.TunnelDNS != nil {
		warnIfIgnored("tunnel-dns")
		opts.TunnelDNS = *settings.TunnelDNS
	}
	if settings.OverrideDNS != nil {
		warnIfIgnored("override-dns")
		opts.OverrideDNS = *settings.OverrideDNS
	}
	if servers := settings.UpstreamDNS(); len(servers) > 0 {
		warnIfIgnored("upstream-dns")
		opts.UpstreamDNS = make([]string, len(servers))
		for i, server := range servers {
			opts.UpstreamDNS[i] = net.JoinHostPort(server, "53")
		}
	}
	if matchDomains := settings.ManagedMatchDomains(); len(matchDomains) > 0 {
		warnIfIgnored("match-domains")
		opts.MatchDomains = matchDomains
	}
	if settings.PreferLocalRoutes != nil {
		warnIfIgnored("prefer-local-routes")
		opts.PreferLocalRoutes = *settings.PreferLocalRoutes
	}
	if settings.ExitNodeTakesPrecedence != nil {
		warnIfIgnored("exit-node-takes-precedence")
		opts.ExitNodeTakesPrecedence = *settings.ExitNodeTakesPrecedence
	}
	if settings.MTU != nil {
		warnIfIgnored("mtu")
		opts.MTU = *settings.MTU
	}
}

// forwardedUpArgs returns the flags that pass the settings resolved for this
// run to the process that runs the tunnel: the detached subprocess, or on
// Windows the client service. Credentials are not included.
func forwardedUpArgs(cmd *cobra.Command, opts *ClientUpCmdOpts, orgID, endpoint string) []string {
	var cmdArgs []string

	// Add org flag if needed (required for subprocess, which runs as
	// root and won't have user's config)
	if orgID != "" {
		cmdArgs = append(cmdArgs, "--org", orgID)
	}

	// Always pass endpoint to subprocess (required, subprocess won't have user's config)
	// Get endpoint from flag or hostname config (same logic as attached mode)
	cmdArgs = append(cmdArgs, "--endpoint", endpoint)

	// Optional flags - only include if they were explicitly set
	// Always forwarded, as are the other settings below that org config or
	// the server can set: the subprocess must not fall back to its own
	// config for a value already resolved here.
	cmdArgs = append(cmdArgs, "--mtu", fmt.Sprintf("%d", opts.MTU))
	if cmd.Flags().Changed("netstack-dns") {
		cmdArgs = append(cmdArgs, "--netstack-dns", opts.DNS)
	}
	if cmd.Flags().Changed("interface-name") {
		cmdArgs = append(cmdArgs, "--interface-name", opts.InterfaceName)
	}
	if cmd.Flags().Changed("log-level") {
		cmdArgs = append(cmdArgs, "--log-level", opts.LogLevel)
	}
	if cmd.Flags().Changed("http-addr") {
		cmdArgs = append(cmdArgs, "--http-addr", opts.HTTPAddr)
	}
	if cmd.Flags().Changed("ping-interval") {
		cmdArgs = append(cmdArgs, "--ping-interval", opts.PingInterval.String())
	}
	if cmd.Flags().Changed("ping-timeout") {
		cmdArgs = append(cmdArgs, "--ping-timeout", opts.PingTimeout.String())
	}
	if cmd.Flags().Changed("holepunch") {
		if opts.Holepunch {
			cmdArgs = append(cmdArgs, "--holepunch")
		} else {
			cmdArgs = append(cmdArgs, "--holepunch=false")
		}
	}
	if cmd.Flags().Changed("tls-client-cert") {
		cmdArgs = append(cmdArgs, "--tls-client-cert", opts.TlsClientCert)
	}
	cmdArgs = append(cmdArgs, fmt.Sprintf("--override-dns=%t", opts.OverrideDNS))
	cmdArgs = append(cmdArgs, fmt.Sprintf("--tunnel-dns=%t", opts.TunnelDNS))
	if len(opts.UpstreamDNS) > 0 {
		// Comma sep
		cmdArgs = append(cmdArgs, "--upstream-dns", strings.Join(opts.UpstreamDNS, ","))
	}
	if len(opts.MatchDomains) > 0 {
		// Always forwarded (rather than gated on Changed) since it may have
		// come from the persisted config rather than the flag, and the
		// subprocess (running as root) may not have access to that config.
		cmdArgs = append(cmdArgs, "--match-domains", config.FormatMatchDomains(opts.MatchDomains))
	}
	cmdArgs = append(cmdArgs, fmt.Sprintf("--prefer-local-routes=%t", opts.PreferLocalRoutes))
	cmdArgs = append(cmdArgs, fmt.Sprintf("--exit-node-takes-precedence=%t", opts.ExitNodeTakesPrecedence))
	if opts.DisableRelay {
		cmdArgs = append(cmdArgs, "--disable-relay")
	}
	if opts.DisableJIT {
		cmdArgs = append(cmdArgs, "--disable-jit")
	}
	if opts.SubnetRouter {
		cmdArgs = append(cmdArgs, "--subnet-router")
	}
	if len(opts.GatewaySiteIDs) > 0 {
		ids := make([]string, len(opts.GatewaySiteIDs))
		for i, id := range opts.GatewaySiteIDs {
			ids[i] = strconv.Itoa(id)
		}
		cmdArgs = append(cmdArgs, "--exit-node-site-ids", strings.Join(ids, ","))
		cmdArgs = append(cmdArgs, "--exit-node-resource-id", strconv.Itoa(opts.GatewaySiteResourceID))
	}

	return cmdArgs
}

func clientUpMain(cmd *cobra.Command, opts *ClientUpCmdOpts, extraArgs []string) error {
	apiClient := api.FromContext(cmd.Context())
	accountStore := config.AccountStoreFromContext(cmd.Context())
	cfg := config.ConfigFromContext(cmd.Context())

	// Fall back to the persisted config value when --match-domains wasn't
	// explicitly passed. Resolved here (rather than left to the subprocess,
	// which runs as root and may not have access to the user's config) so it
	// can be forwarded to the subprocess unconditionally below.
	if !cmd.Flags().Changed("match-domains") && cfg.IsSet("up.match_domains_dns") {
		opts.MatchDomains = cfg.Up.MatchDomains
	}

	if opts.ID == "" && opts.Secret == "" {
		if state := companion.StateFromContext(cmd.Context()); state.Enabled {
			err := fmt.Errorf("companion mode is enabled, so connect from %s", state.ProviderName)
			logger.Error("Error: %v", err)
			logger.Info("To run the tunnel from the CLI, pass --id and --secret, or run 'pangolin companion disable'.")
			return err
		}
	}

	// Check if a client is already running
	olmClient := olm.NewClient(olm.CLISocketPath())
	if olmClient.IsRunning() {
		err := errors.New("a client is already running")
		logger.Error("Error: %v", err)
		return err
	}

	// Use provided flags whenever possible.
	// No user session is needed when passing these directly,
	// so continue even if not logged in.
	olmID := opts.ID
	olmSecret := opts.Secret

	credentialsFromKeyring := olmID == "" && olmSecret == ""

	// Set when we were spawned by a parent `pangolin up` that has already
	// resolved settings and forwarded them as flags.
	isSubprocess := os.Getenv("PANGOLIN_SUBPROCESS") == "1"

	// Determine endpoint early
	var endpoint string
	if opts.Endpoint != "" {
		endpoint = opts.Endpoint
	} else if credentialsFromKeyring {
		activeAccount, err := accountStore.ActiveAccount()
		if err != nil {
			logger.Error("Error: %v. Run `pangolin login` to login", err)
			return err
		}
		endpoint = activeAccount.Host
	}

	if endpoint == "" {
		err := errors.New("endpoint is required")
		logger.Error("Error: %v", err)
		logger.Info("Please login with a host or provide the --endpoint flag.")
		return err
	}

	// Check server health before doing anything else
	// If credentials come from keyring, use the configured API client
	// Otherwise, create a temporary client for the endpoint
	var healthClient *api.Client
	if credentialsFromKeyring {
		healthClient = apiClient
	} else {
		// Create a temporary client for health check
		var err error
		healthClient, err = api.InitClient(endpoint, "", cfg.SessionCookieName)
		if err != nil {
			logger.Error("Error: failed to create API client for health check: %v", err)
			return err
		}
	}

	if opts.TlsClientCert != "" {
		if err := healthClient.SetTLSClientCert(opts.TlsClientCert); err != nil {
			logger.Error("Error: failed to load TLS client certificate: %v", err)
			return err
		}
	}

	healthOk, healthErr := healthClient.CheckHealth()
	if healthErr != nil || !healthOk {
		err := fmt.Errorf("the server appears to be down: %w", healthErr)
		logger.Error("Error: %v", err)
		logger.Info("Please check that the server is running and accessible.")
		return err
	}

	if credentialsFromKeyring {
		activeAccount, err := accountStore.ActiveAccount()
		if err != nil {
			logger.Error("Error: %v. Run `pangolin login` to login", err)
			return err
		}

		// Ensure OLM credentials exist and are valid
		newCredsGenerated, err := utils.EnsureOlmCredentials(apiClient, activeAccount)
		if err != nil {
			if errors.Is(err, utils.ErrSudoRequired) {
				logger.Error("%v", err)
			} else {
				logger.Error("Failed to ensure OLM credentials: %v", err)
			}
			return err
		}

		if newCredsGenerated {
			// fmt.Println("New creds generated saving them")
			// Update the account in the store since ActiveAccount() returns a copy
			if err := accountStore.UpdateActiveAccount(activeAccount); err != nil {
				logger.Error("Failed to update account in store: %v", err)
				return err
			}
			err := accountStore.Save()
			if err != nil {
				logger.Error("Failed to save accounts to store: %v", err)
				return err
			}
		}

		olmID = activeAccount.OlmCredentials.ID
		olmSecret = activeAccount.OlmCredentials.Secret
	}

	orgID := opts.OrgID

	// If no organization ID is specified, then use the active user's
	// selected organization if possible.
	if orgID == "" && credentialsFromKeyring {
		activeAccount, _ := accountStore.ActiveAccount()

		if activeAccount.OrgID == "" {
			err := errors.New("organization not selected")
			logger.Error("Error: %v", err)
			logger.Info("Run `pangolin select org` to select an organization or pass --org [id] to the command")
			return err
		}

		orgID = activeAccount.OrgID
	}

	// Settings are resolved here, in the parent process, and forwarded to the
	// subprocess as flags. A user session fetches them with the session; a
	// machine client (--id/--secret) fetches them with its olm credentials.
	// The subprocess doesn't fetch again.
	orgConfig := cfg.Orgs[orgID]
	applyOrgConfig(cmd, opts, orgConfig)

	var serverSettings *config.ClientSettings
	var machineExitNodeSiteIDs []int
	if credentialsFromKeyring {
		if activeAccount, err := accountStore.ActiveAccount(); err == nil {
			serverSettings = utils.RefreshClientSettings(apiClient.GetMyClientSettings, accountStore, activeAccount, orgID)
		}
	} else if !isSubprocess {
		res, err := healthClient.GetOlmClientSettings(olmID, olmSecret, orgID)
		if err != nil {
			// Nothing is cached for machine clients, so this connects with
			// the local settings only.
			logger.Warning("Could not fetch client settings from the server (%v); using local settings", err)
		} else {
			serverSettings = res.Settings
			machineExitNodeSiteIDs = res.ExitNodeSiteIDs
		}
	}
	applyServerSettings(cmd, opts, serverSettings)

	// Same as match-domains: resolved here so it can be forwarded to the
	// subprocess, which may not have access to the user's config. Verified
	// against the server when we have a user session, so a deleted exit node
	// isn't applied. An exit node the server locks beats the exit node flags.
	exitNodeLocked := serverSettings.LockedExitNode() != 0
	if exitNodeLocked && (opts.ExitNode != "" || cmd.Flags().Changed("exit-node-site-ids")) {
		logger.Warning("Ignoring the exit node flags: the exit node is locked by your organization")
	}
	if !cmd.Flags().Changed("exit-node-site-ids") || exitNodeLocked {
		var list func(string) ([]api.SiteResource, error)
		savedResourceID := 0
		if credentialsFromKeyring {
			list = apiClient.ListGatewayResources
			if activeAccount, err := accountStore.ActiveAccount(); err == nil {
				savedResourceID = config.EffectiveExitNode(serverSettings, activeAccount.ExitNode(orgID), orgConfig)
			}
		}
		if opts.ExitNode != "" && !exitNodeLocked {
			// Overrides the saved exit node for this run only; the saved one
			// is left as is.
			var err error
			opts.GatewaySiteResourceID, opts.GatewaySiteIDs, err = resolveExitNodeByNiceID(opts.ExitNode, orgID, list)
			if err != nil {
				logger.Error("Error: %v", err)
				return err
			}
		} else if resourceID := config.EffectiveExitNode(serverSettings, 0, orgConfig); !credentialsFromKeyring && serverSettings != nil && resourceID != 0 && resourceID == serverSettings.ExitNodeSiteResourceID {
			// Machine client: it can't list site resources, so the server
			// sent the exit node's sites along with the settings.
			if len(machineExitNodeSiteIDs) > 0 {
				opts.GatewaySiteResourceID, opts.GatewaySiteIDs = resourceID, machineExitNodeSiteIDs
			} else {
				logger.Warning("The exit node set by your organization is disabled or has no sites; not using it")
			}
		} else {
			opts.GatewaySiteResourceID, opts.GatewaySiteIDs = utils.ResolveSavedExitNode(savedResourceID, orgID, list)
		}
	} else if len(opts.GatewaySiteIDs) > 0 && opts.GatewaySiteResourceID <= 0 {
		err := fmt.Errorf("--exit-node-site-ids requires --exit-node-resource-id")
		logger.Error("%v", err)
		return err
	}

	// Handle log file setup - if detached mode, always use log file
	var logFile string
	if !opts.Attached {
		logFile = cfg.LogFile
	}

	// Handle detached mode - subprocess self without --attach flag
	// Skip detached mode if we're a subprocess spawned by the parent process
	// We use an environment variable to detect this, rather than checking if running as root,
	// because the user might run "sudo pangolin up" directly and still expect the TUI
	if !opts.Attached && !isSubprocess {
		executable, err := os.Executable()
		if err != nil {
			logger.Error("Error: failed to get executable path: %v", err)
			return err
		}

		// Settings resolved above (flags, env, config file, org config,
		// server) are forwarded as flags: the process that runs the tunnel
		// runs elevated and may not see this user's config.
		forwardArgs := append(forwardedUpArgs(cmd, opts, orgID, endpoint), extraArgs...)

		if runtime.GOOS == "windows" {
			// Windows runs the tunnel under the client service, which
			// starts `pangolin up client --attach` with these args. The
			// credentials go in the service environment, not the args.
			if err := runWindowsMachineClient(olmID, olmSecret, forwardArgs); err != nil {
				logger.Error("Error: %v", err)
				return err
			}
			return nil
		}

		// OLM credentials are always included (from flags, config, or newly created)
		cmdArgs := append([]string{"up", "client", "--id", olmID, "--secret", olmSecret}, forwardArgs...)

		// Create command - subprocess should run with elevated permissions
		var procCmd *exec.Cmd
		if runtime.GOOS != "windows" {
			// Build shell command with proper quoting using printf %q
			var shellArgs []string
			shellArgs = append(shellArgs, executable)
			shellArgs = append(shellArgs, cmdArgs...)
			// Export environment variables:
			// - PANGOLIN_SUBPROCESS=1 to indicate this is a spawned subprocess (not direct user invocation)
			// - PANGOLIN_CREDENTIALS_FROM_KEYRING=1 to indicate credentials came from config
			shellCmd := "export PANGOLIN_SUBPROCESS=1 && "
			if credentialsFromKeyring {
				shellCmd += "export PANGOLIN_CREDENTIALS_FROM_KEYRING=1 && "
			}
			// Build command: nohup executable args >/dev/null 2>&1 &
			shellCmd += "nohup"
			for _, arg := range shellArgs {
				shellCmd += " " + fmt.Sprintf("%q", arg)
			}
			shellCmd += " >/dev/null 2>&1 &"

			// If already running as root, skip sudo wrapper to avoid potential issues
			// with sudo behaving differently when invoked by root
			if os.Geteuid() == 0 {
				procCmd = exec.Command("sh", "-c", shellCmd)
			} else {
				// Use sudo with a shell wrapper to background the subprocess
				// This allows sudo to exit immediately after starting the subprocess
				// The subprocess needs root access for network interface creation
				procCmd = exec.Command("sudo", "sh", "-c", shellCmd)
				// Connect stdin/stderr so sudo can prompt for password interactively
				procCmd.Stdin = os.Stdin
				procCmd.Stderr = os.Stderr
			}
			procCmd.Stdout = nil
		}

		// Start the process
		if err := procCmd.Start(); err != nil {
			logger.Error("Error: failed to start detached process: %v", err)
			return err
		}

		// Wait for sudo to complete (password prompt + subprocess start)
		// The shell wrapper backgrounds the subprocess, so sudo exits immediately
		if err := procCmd.Wait(); err != nil {
			logger.Error("Error: failed to start subprocess: %v", err)
			return err
		}

		// In silent mode, skip TUI and just exit after starting the process
		if opts.Silent {
			return nil
		}

		// Show loading indicator until the client is connected and registered
		completed, statusError, err := tui.NewLoading(tui.LoadingConfig{
			Header: "Starting up client...",
			ExitCondition: func(client *olm.Client, status *olm.StatusResponse) (bool, bool) {
				// Exit when both connected and registered
				if status != nil && status.Connected && status.Registered {
					return true, true
				}
				// Exit on error before registration (handled in statusUpdateMsg)
				return false, false
			},
			OnEarlyExit: func(client *olm.Client) {
				// Kill the subprocess if user exits early
				if client.IsRunning() {
					_, _ = client.Exit()
				}
			},
			OnError: func(client *olm.Client, statusError *olm.StatusError) {
				// Stop the client on error (error will be printed after TUI exits)
				if client.IsRunning() {
					_, _ = client.Exit()
				}
			},
			StatusFormatter: func(isRunning bool, status *olm.StatusResponse) string {
				if !isRunning || status == nil {
					return "Starting"
				}
				// Show error if present
				if status.Error != nil {
					return fmt.Sprintf("Error: %s", status.Error.Message)
				}
				// Status is only "Connected" when both connected and registered
				if status.Connected && status.Registered {
					return "Connected"
				} else if status.Registered {
					return "Registered"
				}
				return "Starting"
			},
		})
		if err != nil {
			logger.Error("Error: %v", err)
			return err
		}

		// Print error after TUI exits if there was one
		if statusError != nil {
			logger.Error("Connection error: %s", statusError.Message)
			return fmt.Errorf("connection failed: %s", statusError.Message)
		}

		// Check if the process completed successfully or was killed
		if !completed {
			// User exited early - subprocess was killed
			logger.Info("Client process killed")
		} else {
			// Completed successfully
			logger.Success("Client interface created successfully")
		}
		return nil
	}

	enableAPI := defaultEnableAPI

	// In detached mode, API cannot be disabled (required for status/control)
	if !opts.Attached && !enableAPI {
		enableAPI = true
	}

	// A Unix socket, or on Windows the CLI's own named pipe (distinct from
	// the desktop app's). internal/olm.NewClient("") falls back to it, so
	// `status`/`down`/`logs` can find this instance.
	socketPath := olm.CLISocketPath()

	upstreamDNS := make([]string, 0, len(opts.UpstreamDNS))
	for _, server := range opts.UpstreamDNS {
		server = strings.TrimSpace(server)
		if server == "" {
			continue
		}

		if !strings.Contains(server, ":") {
			server = fmt.Sprintf("%s:53", server)
		}

		upstreamDNS = append(upstreamDNS, server)
	}

	// Setup log file if specified
	if logFile != "" {
		if err := setupLogFile(cfg.LogFile); err != nil {
			logger.Error("Error: failed to setup log file: %v", err)
			return err
		}
	}

	// Get UserToken from config if credentials came from config
	// Check environment variable to distinguish between:
	// - Parent process passing id/secret from config (should fetch userToken)
	// - User directly passing id/secret (should NOT fetch userToken)
	var userToken string
	credentialsFromKeyringEnv := os.Getenv("PANGOLIN_CREDENTIALS_FROM_KEYRING")
	credentialsFromKeyring = credentialsFromKeyringEnv == "1" || credentialsFromKeyring
	if credentialsFromKeyring {
		// Credentials came from config, fetch userToken from secrets
		activeAccount, err := accountStore.ActiveAccount()
		if err != nil {
			logger.Error("Failed to get session token: %v", err)
			return err
		}

		userToken = activeAccount.SessionToken
	}

	// Create context for signal handling and cleanup
	// Derived from the command's context so that the Windows client
	// service, which runs this command in-process, can stop it.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Create OLM GlobalConfig with hardcoded values from Swift
	olmInitConfig := olmpkg.OlmConfig{
		LogLevel:   opts.LogLevel,
		EnableAPI:  enableAPI,
		SocketPath: socketPath,
		HTTPAddr:   opts.HTTPAddr,
		Version:    versionpkg.Version,
		Agent:      defaultAgent,
		OlmVersion: versionpkg.OlmVersionOverride,
		// Spawn the pangolin binary itself in watchdog mode after a DNS
		// override is installed. The watchdog will reset DNS if this
		// process dies before it can restore the original configuration.
		WatchdogSubcommand: []string{"watchdog"},
		WatchdogLogFile:    cfg.LogFile,
		OnTerminated: func() {
			logger.Info("Client process terminated")
			stop()
			os.Exit(0)
		},
		OnAuthError: func(statusCode int, message string) {
			logger.Error("Authentication error: %d %s", statusCode, message)
			stop()
			os.Exit(1)
		},
		OnExit: func() {
			logger.Info("Client process exiting")
			os.Exit(0)
		},
	}

	// Only collect fingerprint for user devices; machine clients (id/secret provided) skip it
	var initialFingerprint, initialPostures map[string]interface{}
	if credentialsFromKeyring {
		initialFp := fingerprint.GatherFingerprintInfo()
		initialFingerprint = initialFp.ToMap()
		initialPostures = fingerprint.GatherPostureChecks().ToMap()

		// Write the fingerprint to disk immediately so it's available for other processes
		if fingerprintFilePath, err := config.GetFingerprintFilePath(); err == nil && fingerprintFilePath != "" {
			if fingerprintDir, err := config.GetFingerprintDir(); err == nil && fingerprintDir != "" {
				_ = os.MkdirAll(fingerprintDir, 0o755)
			}
			_ = os.WriteFile(fingerprintFilePath, []byte(initialFp.PlatformFingerprint), 0o644)
		}
	}

	tunnelConfig := olmpkg.TunnelConfig{
		Endpoint:                          endpoint,
		ID:                                olmID,
		Secret:                            olmSecret,
		OrgID:                             orgID,
		MTU:                               opts.MTU,
		DNS:                               opts.DNS,
		InterfaceName:                     opts.InterfaceName,
		Holepunch:                         opts.Holepunch,
		TlsClientCert:                     opts.TlsClientCert,
		PingIntervalDuration:              opts.PingInterval,
		PingTimeoutDuration:               opts.PingTimeout,
		OverrideDNS:                       opts.OverrideDNS,
		TunnelDNS:                         opts.TunnelDNS,
		UpstreamDNS:                       upstreamDNS,
		MatchDomains:                      opts.MatchDomains,
		PreferLocalRoutes:                 opts.PreferLocalRoutes,
		DisableRoutesAndAliasesOnExitNode: opts.ExitNodeTakesPrecedence,
		DisableRelay:                      opts.DisableRelay,
		DisableJIT:                        opts.DisableJIT,
		GatewaySiteIds:                    opts.GatewaySiteIDs,
		GatewaySiteResourceId:             opts.GatewaySiteResourceID,
		SubnetRouter:                      opts.SubnetRouter,
		UserToken:                         userToken,
		InitialFingerprint:                initialFingerprint,
		InitialPostures:                   initialPostures,
		EnableUAPI:                        false, // ONLY FOR DEBUG: TODO MAKE FALSE
	}

	// Check if running with elevated permissions (required for network interface creation)
	// This check is only for attached mode; in detached mode, the subprocess runs elevated
	if runtime.GOOS != "windows" {
		if os.Geteuid() != 0 {
			err := errors.New("elevated permissions are required for network interface creation")
			logger.Error("Error: %v", err)
			logger.Info("Please run with sudo or use detached mode (default) to run the subprocess elevated.")
			return err
		}
	} else if err := requireWindowsService(); err != nil {
		logger.Error("Error: %v", err)
		return err
	}

	olm, err := olmpkg.Init(ctx, olmInitConfig)
	if err != nil {
		logger.Error("Error: failed to init olm: %v", err)
		return err
	}
	defer olm.Close()

	// Only run ongoing fingerprint updates for user devices
	if credentialsFromKeyring {
		cancelFingerprinting := startFingerprinting(olm)
		defer cancelFingerprinting()
	}

	if enableAPI {
		_ = olm.StartApi()
	}

	// Run StartTunnel in a goroutine so org switching can restart it
	// without causing the CLI process to exit
	go olm.StartTunnel(tunnelConfig)

	// Block on context to keep process alive
	<-ctx.Done()
	logger.Info("Received shutdown signal, stopping tunnel")

	return nil
}

// setupLogFile sets up file logging with rotation
func setupLogFile(logPath string) error {
	logDir := filepath.Dir(logPath)

	// Rotate log file if needed
	err := rotateLogFile(logDir, logPath)
	if err != nil {
		// Log warning but continue
		log.Printf("Warning: failed to rotate log file: %v", err)
	}

	// Open log file for appending
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o666)
	if err != nil {
		return fmt.Errorf("failed to open log file: %v", err)
	}

	// Set the logger output
	newtLogger.GetLogger().SetOutput(file)

	// log.Printf("Logging to file: %s", logPath)
	return nil
}

// rotateLogFile handles daily log rotation
func rotateLogFile(logDir string, logFile string) error {
	// Get current log file info
	info, err := os.Stat(logFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // No current log file to rotate
		}
		return fmt.Errorf("failed to stat log file: %v", err)
	}

	// Check if log file is from today
	now := time.Now()
	fileTime := info.ModTime()

	// If the log file is from today, no rotation needed
	if now.Year() == fileTime.Year() && now.YearDay() == fileTime.YearDay() {
		return nil
	}

	// Create rotated filename with date
	rotatedName := fmt.Sprintf("client-%s.log", fileTime.Format("2006-01-02"))
	rotatedPath := filepath.Join(logDir, rotatedName)

	// Rename current log file to dated filename
	err = os.Rename(logFile, rotatedPath)
	if err != nil {
		return fmt.Errorf("failed to rotate log file: %v", err)
	}

	// Clean up old log files (keep last 30 days)
	cleanupOldLogFiles(logDir, 30)
	return nil
}

// cleanupOldLogFiles removes log files older than specified days
func cleanupOldLogFiles(logDir string, daysToKeep int) {
	cutoff := time.Now().AddDate(0, 0, -daysToKeep)
	files, err := os.ReadDir(logDir)
	if err != nil {
		return
	}

	for _, file := range files {
		if !file.IsDir() && strings.HasPrefix(file.Name(), "client-") && strings.HasSuffix(file.Name(), ".log") {
			filePath := filepath.Join(logDir, file.Name())
			info, err := file.Info()
			if err != nil {
				continue
			}
			if info.ModTime().Before(cutoff) {
				_ = os.Remove(filePath)
			}
		}
	}
}

func startFingerprinting(o *olmpkg.Olm) context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())

	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()

		fingerprintFilePath, _ := config.GetFingerprintFilePath()
		fingerprintDir, _ := config.GetFingerprintDir()

		// Ensure the fingerprint directory exists
		if fingerprintDir != "" {
			_ = os.MkdirAll(fingerprintDir, 0o755)
		}

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				fp := fingerprint.GatherFingerprintInfo()
				postures := fingerprint.GatherPostureChecks()

				if fingerprintFilePath != "" {
					_ = os.WriteFile(fingerprintFilePath, []byte(fp.PlatformFingerprint), 0o644)
				}

				o.SetFingerprint(fp.ToMap())
				o.SetPostures(postures.ToMap())
			}
		}
	}()

	return cancel
}
