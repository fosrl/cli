package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/fosrl/cli/internal/logger"
	olmdns "github.com/fosrl/olm/dns"
	"github.com/spf13/viper"
)

type Config struct {
	// All operations must happen to the configuration file,
	// so they must operate on separate Viper instances.
	v *viper.Viper

	LogLevel             logger.LogLevel      `mapstructure:"log_level" json:"log_level"`
	LogFile              string               `mapstructure:"log_file" json:"log_file"`
	DisableUpdateCheck   bool                 `mapstructure:"disable_update_check" json:"disable_update_check"`
	DisableCompanionMode bool                 `mapstructure:"disable_companion_mode" json:"disable_companion_mode"`
	CompanionAppDataDirs CompanionAppDataDirs `mapstructure:"companion_app_data_dirs" json:"companion_app_data_dirs"`
	Up                   UpConfig             `mapstructure:"up" json:"up,omitempty"`

	// SessionCookieName overrides the cookie name used for the CLI's session
	// token. Empty means the API client's built-in default is used.
	SessionCookieName string `mapstructure:"session_cookie_name" json:"session_cookie_name,omitempty"`

	// APIEndpoint is the integration API URL `pangolin api` calls (for
	// example https://api.example.com). Empty means Pangolin Cloud's when
	// the logged-in account is on Pangolin Cloud.
	APIEndpoint string `mapstructure:"api_endpoint" json:"api_endpoint,omitempty"`

	// Orgs holds per-org overrides of Up, keyed by org ID. Precedence when
	// connecting to an org: server settings > its entry here > Up.
	Orgs map[string]OrgConfig `mapstructure:"orgs" json:"orgs,omitempty"`
}

// OrgConfig is the per-org version of UpConfig, plus ExitNodeResourceID: an
// exit node only means something within one org, so it has no global
// equivalent.
type OrgConfig struct {
	TunnelDNS               *bool                `mapstructure:"tunnel_dns" json:"tunnel_dns,omitempty"`
	UpstreamDNS             []string             `mapstructure:"upstream_dns" json:"upstream_dns,omitempty"`
	OverrideDNS             *bool                `mapstructure:"override_dns" json:"override_dns,omitempty"`
	MatchDomains            []olmdns.MatchDomain `mapstructure:"match_domains_dns" json:"match_domains_dns,omitempty"`
	PreferLocalRoutes       *bool                `mapstructure:"prefer_local_routes" json:"prefer_local_routes,omitempty"`
	ExitNodeTakesPrecedence *bool                `mapstructure:"exit_node_takes_precedence" json:"exit_node_takes_precedence,omitempty"`
	MTU                     *int                 `mapstructure:"mtu" json:"mtu,omitempty"`
	ExitNodeResourceID      *int                 `mapstructure:"exit_node_resource_id" json:"exit_node_resource_id,omitempty"`
}

// IsEmpty reports whether the org overrides nothing.
func (o OrgConfig) IsEmpty() bool {
	return o.TunnelDNS == nil && o.UpstreamDNS == nil && o.OverrideDNS == nil &&
		o.MatchDomains == nil && o.PreferLocalRoutes == nil &&
		o.ExitNodeTakesPrecedence == nil && o.MTU == nil && o.ExitNodeResourceID == nil
}

// UpConfig holds persistent defaults for pangolin up DNS-related flags.
// Pointer bools distinguish unset from explicitly false.
type UpConfig struct {
	TunnelDNS   *bool    `mapstructure:"tunnel_dns" json:"tunnel_dns,omitempty"`
	UpstreamDNS []string `mapstructure:"upstream_dns" json:"upstream_dns,omitempty"`
	OverrideDNS *bool    `mapstructure:"override_dns" json:"override_dns,omitempty"`

	// MatchDomains are the match and route names: FQDN wildcard patterns
	// (using * and ? wildcards, e.g. "*.proxy.internal") for the names olm
	// should look up. Each entry is a pattern string or an object that also
	// names the pattern's own DNS servers and whether to query them through
	// the tunnel (see olm's dns.MatchDomain). Entries are checked in order and
	// the first match wins. Names that don't match any pattern are sent
	// directly to the host's system DNS servers. Used as the default for
	// `pangolin up`'s --match-domains flag when the flag isn't passed
	// explicitly. Empty means every name is looked up (the feature is off).
	MatchDomains []olmdns.MatchDomain `mapstructure:"match_domains_dns" json:"match_domains_dns"`

	// PreferLocalRoutes, when enabled, adds tunnel routes with a high metric so
	// overlapping local/connected routes take precedence over the VPN route to
	// the same destination. Used as the default for `pangolin up`'s
	// --prefer-local-routes flag when the flag isn't passed explicitly.
	// Defaults to false.
	PreferLocalRoutes *bool `mapstructure:"prefer_local_routes" json:"prefer_local_routes,omitempty"`

	// ExitNodeTakesPrecedence, when enabled, stops routes from being added
	// for individual resources and stops their aliases from being resolved,
	// so all traffic is sent through the exit node instead of directly to
	// resources. Used as the default for `pangolin up`'s
	// --exit-node-takes-precedence flag when the flag isn't passed
	// explicitly. Defaults to false.
	ExitNodeTakesPrecedence *bool `mapstructure:"exit_node_takes_precedence" json:"exit_node_takes_precedence,omitempty"`

	// MTU is the tunnel MTU. Used as the default for `pangolin up`'s --mtu flag
	// when the flag isn't passed explicitly.
	MTU *int `mapstructure:"mtu" json:"mtu,omitempty"`
}

// CompanionAppDataDirs holds per-platform overrides for the desktop app data directory.
type CompanionAppDataDirs struct {
	Windows string `mapstructure:"windows" json:"windows,omitempty"`
	Darwin  string `mapstructure:"darwin" json:"darwin,omitempty"`
	Linux   string `mapstructure:"linux" json:"linux,omitempty"`
}

// ConfigOptions is the registry of keys supported by pangolin config get/set/list.
var ConfigOptions = []string{
	"log_level",
	"disable_update_check",
	"disable_companion_mode",
	"up.tunnel_dns",
	"up.upstream_dns",
	"up.override_dns",
	"up.match_domains_dns",
	"up.prefer_local_routes",
	"up.exit_node_takes_precedence",
	"up.mtu",
	"session_cookie_name",
	"api_endpoint",
}

// OrgConfigOptions is the registry of keys that can be set per org with
// pangolin config set --org. up.exit_node_resource_id is only valid per org.
var OrgConfigOptions = []string{
	"up.tunnel_dns",
	"up.upstream_dns",
	"up.override_dns",
	"up.match_domains_dns",
	"up.prefer_local_routes",
	"up.exit_node_takes_precedence",
	"up.mtu",
	"up.exit_node_resource_id",
}

// IsOrgConfigKey reports whether key can be set per org.
func IsOrgConfigKey(key string) bool {
	return slices.Contains(OrgConfigOptions, key)
}

// SupportedConfigKeys returns the settable config keys.
func SupportedConfigKeys() []string {
	out := make([]string, len(ConfigOptions))
	copy(out, ConfigOptions)
	return out
}

// CompanionAppDataDirForPlatform returns the configured override for the current OS.
func (c *Config) CompanionAppDataDirForPlatform() string {
	return companionAppDataDirForGOOS(c, runtime.GOOS)
}

func companionAppDataDirForGOOS(c *Config, goos string) string {
	switch goos {
	case "windows":
		return c.CompanionAppDataDirs.Windows
	case "darwin":
		return c.CompanionAppDataDirs.Darwin
	case "linux":
		return c.CompanionAppDataDirs.Linux
	default:
		return ""
	}
}

func newConfigViper() (*viper.Viper, error) {
	v := viper.New()

	dir, err := GetPangolinConfigDir()
	if err != nil {
		return nil, err
	}

	// Bind to environment variables of the same name
	v.SetEnvPrefix("PANGOLIN_CLI")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	configFile := filepath.Join(dir, "config.json")
	v.SetConfigFile(configFile)
	v.SetConfigType("json")

	defaultLogPath := defaultLogPath()

	// Defaults
	v.SetDefault("log_level", "info")
	v.SetDefault("log_file", defaultLogPath)
	v.SetDefault("disable_update_check", IsExternallyManaged())
	v.SetDefault("disable_companion_mode", false)
	v.SetDefault("companion_app_data_dirs", map[string]string{})
	v.SetDefault("up.match_domains_dns", []olmdns.MatchDomain{})

	return v, nil
}

func LoadConfig() (*Config, error) {
	v, err := newConfigViper()
	if err != nil {
		return nil, err
	}

	cfg := Config{v: v}

	if err := v.ReadInConfig(); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if err := v.Unmarshal(&cfg, decodeOptions); err != nil {
				return nil, err
			}

			return &cfg, nil
		}

		return nil, err
	}

	if err := v.Unmarshal(&cfg, decodeOptions); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func (c *Config) Validate() error {
	switch c.LogLevel {
	case logger.LogLevelDebug, logger.LogLevelInfo:
		return nil
	default:
		return fmt.Errorf("invalid log level: %v", c.LogLevel)
	}
}

// CompanionModeEnabled reports whether companion mode is enabled in config.
func (c *Config) CompanionModeEnabled() bool {
	return !c.DisableCompanionMode
}

// SetCompanionModeEnabled updates the companion mode config flag.
func (c *Config) SetCompanionModeEnabled(enabled bool) {
	c.DisableCompanionMode = !enabled
}

// IsSet reports whether key was set via config file or environment variable.
// Keys that only have a built-in default are not considered set.
func (c *Config) IsSet(key string) bool {
	return c.v.IsSet(key)
}

// GetBool returns the boolean value for key from the merged config sources.
func (c *Config) GetBool(key string) bool {
	return c.v.GetBool(key)
}

// GetString returns the string value for key from the merged config sources.
func (c *Config) GetString(key string) string {
	return c.v.GetString(key)
}

// GetStringSlice returns the string slice value for key from the merged config sources.
func (c *Config) GetStringSlice(key string) []string {
	return c.v.GetStringSlice(key)
}

// ConfigFilePath returns the path to the CLI config file.
func ConfigFilePath() (string, error) {
	dir, err := GetPangolinConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// SetKey sets a supported configuration key and syncs the in-memory struct.
func (c *Config) SetKey(key, value string) error {
	switch key {
	case "log_level":
		level := logger.LogLevel(value)
		switch level {
		case logger.LogLevelDebug, logger.LogLevelInfo:
			c.LogLevel = level
			c.v.Set(key, value)
		default:
			return fmt.Errorf("invalid log_level %q: must be debug or info", value)
		}
	case "disable_update_check":
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		c.DisableUpdateCheck = b
		c.v.Set(key, b)
	case "disable_companion_mode":
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		c.DisableCompanionMode = b
		c.v.Set(key, b)
	case "up.tunnel_dns":
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		c.Up.TunnelDNS = &b
		c.v.Set(key, b)
	case "up.override_dns":
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		c.Up.OverrideDNS = &b
		c.v.Set(key, b)
	case "up.upstream_dns":
		servers := splitCommaList(value)
		c.Up.UpstreamDNS = servers
		c.v.Set(key, servers)
	case "up.match_domains_dns":
		domains, err := ParseMatchDomains(value)
		if err != nil {
			return err
		}
		c.Up.MatchDomains = domains
		c.v.Set(key, domains)
	case "up.prefer_local_routes":
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		c.Up.PreferLocalRoutes = &b
		c.v.Set(key, b)
	case "up.exit_node_takes_precedence":
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		c.Up.ExitNodeTakesPrecedence = &b
		c.v.Set(key, b)
	case "up.mtu":
		mtu, err := parseMTU(value)
		if err != nil {
			return err
		}
		c.Up.MTU = &mtu
		c.v.Set(key, mtu)
	case "up.exit_node_resource_id":
		return fmt.Errorf("%s can only be set per organization: pass --org", key)
	case "session_cookie_name":
		c.SessionCookieName = value
		c.v.Set(key, value)
	case "api_endpoint":
		endpoint := ""
		if strings.TrimSpace(value) != "" {
			var err error
			if endpoint, err = NormalizeAPIEndpoint(value); err != nil {
				return err
			}
		}
		c.APIEndpoint = endpoint
		c.v.Set(key, endpoint)
	default:
		return fmt.Errorf("unknown config key %q; supported keys: %s", key, strings.Join(SupportedConfigKeys(), ", "))
	}
	return nil
}

// SetOrgKey sets a config key for a single org, overriding its global value.
func (c *Config) SetOrgKey(orgID, key, value string) error {
	org := c.Orgs[orgID]

	switch key {
	case "up.tunnel_dns", "up.override_dns", "up.prefer_local_routes", "up.exit_node_takes_precedence":
		b, err := parseBool(value)
		if err != nil {
			return err
		}
		switch key {
		case "up.tunnel_dns":
			org.TunnelDNS = &b
		case "up.override_dns":
			org.OverrideDNS = &b
		case "up.prefer_local_routes":
			org.PreferLocalRoutes = &b
		case "up.exit_node_takes_precedence":
			org.ExitNodeTakesPrecedence = &b
		}
	case "up.upstream_dns":
		org.UpstreamDNS = splitCommaList(value)
	case "up.match_domains_dns":
		domains, err := ParseMatchDomains(value)
		if err != nil {
			return err
		}
		org.MatchDomains = domains
	case "up.mtu":
		mtu, err := parseMTU(value)
		if err != nil {
			return err
		}
		org.MTU = &mtu
	case "up.exit_node_resource_id":
		id, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || id <= 0 {
			return fmt.Errorf("invalid exit node resource ID %q", value)
		}
		org.ExitNodeResourceID = &id
	default:
		return fmt.Errorf("%q can't be set per organization; supported keys: %s", key, strings.Join(OrgConfigOptions, ", "))
	}

	if c.Orgs == nil {
		c.Orgs = map[string]OrgConfig{}
	}
	c.Orgs[orgID] = org
	return nil
}

// GetOrgKey returns a string representation of the org's own value for key.
func (c *Config) GetOrgKey(orgID, key string) (string, error) {
	org := c.Orgs[orgID]

	formatBool := func(b *bool) (string, error) {
		if b == nil {
			return "", errOrgConfigKeyUnset(orgID, key)
		}
		return fmt.Sprintf("%t", *b), nil
	}
	formatInt := func(i *int) (string, error) {
		if i == nil {
			return "", errOrgConfigKeyUnset(orgID, key)
		}
		return strconv.Itoa(*i), nil
	}
	formatList := func(list []string) (string, error) {
		if list == nil {
			return "", errOrgConfigKeyUnset(orgID, key)
		}
		return strings.Join(list, ","), nil
	}

	switch key {
	case "up.tunnel_dns":
		return formatBool(org.TunnelDNS)
	case "up.override_dns":
		return formatBool(org.OverrideDNS)
	case "up.prefer_local_routes":
		return formatBool(org.PreferLocalRoutes)
	case "up.exit_node_takes_precedence":
		return formatBool(org.ExitNodeTakesPrecedence)
	case "up.upstream_dns":
		return formatList(org.UpstreamDNS)
	case "up.match_domains_dns":
		if org.MatchDomains == nil {
			return "", errOrgConfigKeyUnset(orgID, key)
		}
		return FormatMatchDomains(org.MatchDomains), nil
	case "up.mtu":
		return formatInt(org.MTU)
	case "up.exit_node_resource_id":
		return formatInt(org.ExitNodeResourceID)
	default:
		return "", fmt.Errorf("%q can't be set per organization; supported keys: %s", key, strings.Join(OrgConfigOptions, ", "))
	}
}

// ResetOrg removes every override for orgID, so it follows the global config
// again.
func (c *Config) ResetOrg(orgID string) {
	delete(c.Orgs, orgID)
}

// GetKey returns a string representation of a supported configuration key.
func (c *Config) GetKey(key string) (string, error) {
	switch key {
	case "log_level":
		return string(c.LogLevel), nil
	case "log_file":
		return c.LogFile, nil
	case "disable_update_check":
		return fmt.Sprintf("%t", c.DisableUpdateCheck), nil
	case "disable_companion_mode":
		return fmt.Sprintf("%t", c.DisableCompanionMode), nil
	case "up.tunnel_dns":
		if !c.IsSet(key) {
			return "", errConfigKeyUnset(key)
		}
		return fmt.Sprintf("%t", c.GetBool(key)), nil
	case "up.override_dns":
		if !c.IsSet(key) {
			return "", errConfigKeyUnset(key)
		}
		return fmt.Sprintf("%t", c.GetBool(key)), nil
	case "up.upstream_dns":
		if !c.IsSet(key) {
			return "", errConfigKeyUnset(key)
		}
		return strings.Join(c.GetStringSlice(key), ","), nil
	case "up.match_domains_dns":
		if !c.IsSet(key) {
			return "", errConfigKeyUnset(key)
		}
		return FormatMatchDomains(c.Up.MatchDomains), nil
	case "up.prefer_local_routes":
		if !c.IsSet(key) {
			return "", errConfigKeyUnset(key)
		}
		return fmt.Sprintf("%t", c.GetBool(key)), nil
	case "up.exit_node_takes_precedence":
		if !c.IsSet(key) {
			return "", errConfigKeyUnset(key)
		}
		return fmt.Sprintf("%t", c.GetBool(key)), nil
	case "up.mtu":
		if !c.IsSet(key) {
			return "", errConfigKeyUnset(key)
		}
		return strconv.Itoa(c.v.GetInt(key)), nil
	case "session_cookie_name":
		return c.SessionCookieName, nil
	case "api_endpoint":
		if c.APIEndpoint == "" {
			return "", errConfigKeyUnset(key)
		}
		return c.APIEndpoint, nil
	default:
		return "", fmt.Errorf("unknown config key %q; supported keys: %s", key, strings.Join(SupportedConfigKeys(), ", "))
	}
}

func errConfigKeyUnset(key string) error {
	return fmt.Errorf("config key %q is not set", key)
}

func errOrgConfigKeyUnset(orgID, key string) error {
	return fmt.Errorf("config key %q is not set for organization %q", key, orgID)
}

func parseMTU(value string) (int, error) {
	mtu, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || mtu < 576 || mtu > 65535 {
		return 0, fmt.Errorf("invalid MTU %q: must be between 576 and 65535", value)
	}
	return mtu, nil
}

// NormalizeAPIEndpoint turns an integration API URL given with or without
// a scheme, trailing slash or /v1 suffix ("api.example.com",
// "https://api.example.com/v1/") into https://host[:port][/prefix].
func NormalizeAPIEndpoint(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("empty integration API URL")
	}
	if !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
		value = "https://" + value
	}
	u, err := url.Parse(value)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid integration API URL %q: expected a URL such as https://api.example.com", value)
	}
	u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), "/v1")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimSuffix(u.String(), "/"), nil
}

func parseBool(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean value %q: use true or false", value)
	}
}

func splitCommaList(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (c *Config) Save() error {
	c.v.Set("log_level", c.LogLevel)
	c.v.Set("log_file", c.LogFile)
	c.v.Set("disable_update_check", c.DisableUpdateCheck)
	c.v.Set("disable_companion_mode", c.DisableCompanionMode)
	c.v.Set("companion_app_data_dirs", c.CompanionAppDataDirs)
	if c.SessionCookieName != "" {
		c.v.Set("session_cookie_name", c.SessionCookieName)
	}
	if c.APIEndpoint != "" {
		c.v.Set("api_endpoint", c.APIEndpoint)
	}

	// Only persist up keys that were explicitly set so we do not write
	// zero-value bools that would later look like intentional overrides.
	if c.Up.TunnelDNS != nil {
		c.v.Set("up.tunnel_dns", *c.Up.TunnelDNS)
	}
	if c.Up.OverrideDNS != nil {
		c.v.Set("up.override_dns", *c.Up.OverrideDNS)
	}
	if c.Up.UpstreamDNS != nil {
		c.v.Set("up.upstream_dns", c.Up.UpstreamDNS)
	}
	if c.Up.MatchDomains != nil {
		c.v.Set("up.match_domains_dns", c.Up.MatchDomains)
	}
	if c.Up.PreferLocalRoutes != nil {
		c.v.Set("up.prefer_local_routes", *c.Up.PreferLocalRoutes)
	}
	if c.Up.ExitNodeTakesPrecedence != nil {
		c.v.Set("up.exit_node_takes_precedence", *c.Up.ExitNodeTakesPrecedence)
	}
	if c.Up.MTU != nil {
		c.v.Set("up.mtu", *c.Up.MTU)
	}
	if c.Orgs != nil {
		c.v.Set("orgs", c.Orgs)
	}

	dir, err := GetPangolinConfigDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	configFile := c.v.ConfigFileUsed()
	if configFile == "" {
		configFile, err = ConfigFilePath()
		if err != nil {
			return err
		}
	}
	if _, err := os.Stat(configFile); errors.Is(err, os.ErrNotExist) {
		return c.v.WriteConfigAs(configFile)
	}

	return c.v.WriteConfig()
}

// GetPangolinConfigDir returns the path to the .pangolin directory and ensures it exists
func GetPangolinConfigDir() (string, error) {
	homeDir, err := userHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to get home directory: %w", err)
	}

	pangolinDir := filepath.Join(homeDir, ".config", "pangolin")

	return pangolinDir, nil
}

// UserHomeDir returns the home directory of the user who invoked the CLI,
// even under sudo. See userHomeDir.
func UserHomeDir() (string, error) {
	return userHomeDir()
}

// userHomeDir returns the home directory of the original user
// (the user who invoked the command, not the effective user when running with sudo).
// This ensures that config files work both with and without sudo.
func userHomeDir() (string, error) {
	// Check if we're running under sudo - SUDO_USER contains the original user
	sudoUser := os.Getenv("SUDO_USER")
	if sudoUser != "" {
		// We're running with sudo, get the original user's home directory
		u, err := user.Lookup(sudoUser)
		if err != nil {
			return "", fmt.Errorf("failed to lookup original user %s: %w", sudoUser, err)
		}
		return u.HomeDir, nil
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home, nil
	}

	// $HOME isn't set - e.g. this process was launched by systemd/launchd/
	// the Windows SCM (see internal/svcmgr), none of which set it for the
	// services they run. Fall back to looking the user up directly via the
	// OS user database (getpwuid, not the environment) rather than failing
	// outright - for a service running as root this reliably resolves to
	// root's actual home directory (e.g. /var/root on macOS, /root on Linux).
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		return u.HomeDir, nil
	}

	return "", errors.New("failed to determine home directory: $HOME is not set")
}

// defaultLogPath returns the default log file path for client logs
func defaultLogPath() string {
	pangolinDir, err := GetPangolinConfigDir()
	if err != nil {
		return "/tmp/olm.log"
	}

	logsDir := filepath.Join(pangolinDir, "logs")
	return filepath.Join(logsDir, "client.log")
}

// GetFingerprintDir returns the directory for storing the platform fingerprint.
// On Linux, this uses /etc/pangolin since the fingerprint is machine-specific
// and needs to be written by a privileged process but readable by all users.
// On other platforms, it falls back to the user config directory.
func GetFingerprintDir() (string, error) {
	// On Linux, prefer /etc/pangolin for system-wide fingerprint storage
	if runtime.GOOS == "linux" {
		return "/etc/pangolin", nil
	}

	// On other platforms, use the user config directory
	return GetPangolinConfigDir()
}

// GetFingerprintFilePath returns the full path to the platform fingerprint file.
func GetFingerprintFilePath() (string, error) {
	dir, err := GetFingerprintDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "platform_fingerprint"), nil
}
