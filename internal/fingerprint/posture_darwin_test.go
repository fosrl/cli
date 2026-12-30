package fingerprint

import "testing"

func describe(state *bool) string {
	switch {
	case state == nil:
		return "unknown"
	case *state:
		return "on"
	}
	return "off"
}

func TestStateOf(t *testing.T) {
	firewallOn, firewallOff := []string{"is enabled", "is blocking all"}, []string{"is disabled"}
	sipOn, sipOff := []string{"status: enabled"}, []string{"status: disabled", "custom configuration"}
	for _, tc := range []struct {
		output  string
		on, off []string
		want    string
	}{
		{"Firewall is enabled. (State = 1)", firewallOn, firewallOff, "on"},
		{"Firewall is blocking all non-essential incoming connections. (State = 2)", firewallOn, firewallOff, "on"},
		{"Firewall is disabled. (State = 0)", firewallOn, firewallOff, "off"},
		{"", firewallOn, firewallOff, "unknown"},
		{"System Integrity Protection status: enabled.", sipOn, sipOff, "on"},
		{"System Integrity Protection status: enabled (Custom Configuration).", sipOn, sipOff, "off"},
	} {
		if got := describe(stateOf(tc.output, tc.on, tc.off)); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.output, got, tc.want)
		}
	}
}

func TestAutoUpdatesFrom(t *testing.T) {
	const allOn = "{\n    AutomaticDownload = 1;\n    AutomaticallyInstallMacOSUpdates = 1;\n    ConfigDataInstall = 1;\n    CriticalUpdateInstall = 1;\n}\n"
	const oneOff = "{\n    AutomaticDownload = 0;\n}\n"
	for name, tc := range map[string]struct {
		outputs []string
		want    string
	}{
		"all on":                    {[]string{"", allOn}, "on"},
		"profile turns one off":     {[]string{oneOff, allOn}, "off"},
		"profile wins over the Mac": {[]string{allOn, oneOff}, "on"},
		"one off, others missing":   {[]string{"", oneOff}, "off"},
		"nothing set":               {[]string{"", ""}, "unknown"},
	} {
		if got := describe(autoUpdatesFrom(tc.outputs...)); got != tc.want {
			t.Errorf("%s: got %s, want %s", name, got, tc.want)
		}
	}
}

func BenchmarkGatherPostureChecks(b *testing.B) {
	for b.Loop() {
		GatherPostureChecks()
	}
}
