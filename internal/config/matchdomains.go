package config

import (
	"encoding/json"
	"reflect"
	"strings"

	olmdns "github.com/fosrl/olm/dns"
	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
)

var (
	matchDomainType      = reflect.TypeOf(olmdns.MatchDomain{})
	matchDomainSliceType = reflect.TypeOf([]olmdns.MatchDomain{})
)

// matchDomainDecodeHook lets viper read match domains the way olm does: each
// entry a pattern string or an object, and a whole list given as one string
// (from an environment variable) either comma-separated or a JSON array.
// mapstructure doesn't call MatchDomain's UnmarshalJSON on its own.
func matchDomainDecodeHook(from, to reflect.Type, data any) (any, error) {
	switch to {
	case matchDomainSliceType:
		if s, ok := data.(string); ok {
			return olmdns.ParseMatchDomains(s)
		}
	case matchDomainType:
		raw, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		var entry olmdns.MatchDomain
		if err := json.Unmarshal(raw, &entry); err != nil {
			return nil, err
		}
		return entry, nil
	}
	return data, nil
}

// decodeOptions are the options for every viper Unmarshal in this package:
// viper's default hooks, with match domains handled first.
var decodeOptions = viper.DecodeHook(mapstructure.ComposeDecodeHookFunc(
	matchDomainDecodeHook,
	mapstructure.StringToTimeDurationHookFunc(),
	mapstructure.StringToSliceHookFunc(","),
))

// ParseMatchDomains parses match domains as given to `pangolin config set` and
// --match-domains: comma-separated patterns, or a JSON array whose entries are
// patterns or objects with a domain, servers and tunnel setting.
func ParseMatchDomains(value string) ([]olmdns.MatchDomain, error) {
	return olmdns.ParseMatchDomains(value)
}

// FormatMatchDomains formats match domains the way ParseMatchDomains reads
// them: comma-separated when every entry is a plain pattern, otherwise as a
// JSON array.
func FormatMatchDomains(entries []olmdns.MatchDomain) string {
	plain := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsPlain() {
			raw, err := json.Marshal(entries)
			if err != nil {
				return ""
			}
			return string(raw)
		}
		plain = append(plain, e.Domain)
	}
	return strings.Join(plain, ",")
}
