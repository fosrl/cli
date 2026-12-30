package fingerprint

import "testing"

func TestNftRulesetInUse(t *testing.T) {
	const olm = "table ip olm_subnet_router {\n\tchain postrouting {\n\t\ttype nat hook postrouting priority srcnat; policy accept;\n\t\tmasquerade\n\t}\n}\n"
	const other = "table inet filter {\n\tchain input {\n\t\ttype filter hook input priority filter; policy drop;\n\t}\n}\n"
	for name, tc := range map[string]struct {
		ruleset string
		want    bool
	}{
		"empty":         {"", false},
		"only olm's":    {olm, false},
		"another table": {other, true},
		"both":          {olm + other, true},
	} {
		if got := nftRulesetInUse(tc.ruleset); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
