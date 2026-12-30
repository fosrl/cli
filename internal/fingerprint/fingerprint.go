package fingerprint

import (
	"encoding/json"
	"maps"
)

type Fingerprint struct {
	Username            string `json:"username"`
	Hostname            string `json:"hostname"`
	Platform            string `json:"platform"`
	OSVersion           string `json:"osVersion"`
	KernelVersion       string `json:"kernelVersion"`
	Architecture        string `json:"arch"`
	DeviceModel         string `json:"deviceModel"`
	SerialNumber        string `json:"serialNumber"`
	PlatformFingerprint string `json:"platformFingerprint"`
}

func (p *Fingerprint) ToMap() map[string]any {
	b, err := json.Marshal(p)
	if err != nil {
		return map[string]any{}
	}

	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]any{}
	}

	return m
}

// PostureChecks are the device's security settings. A check that couldn't be read
// is nil and left out of the report: the server then says so instead of saying it
// is off.
type PostureChecks struct {
	// Platform-agnostic checks

	BiometricsEnabled  *bool `json:"biometricsEnabled,omitempty"`
	DiskEncrypted      *bool `json:"diskEncrypted,omitempty"`
	FirewallEnabled    *bool `json:"firewallEnabled,omitempty"`
	AutoUpdatesEnabled *bool `json:"autoUpdatesEnabled,omitempty"`
	TpmAvailable       *bool `json:"tpmAvailable,omitempty"`

	// Windows-specific posture check information

	WindowsDefenderEnabled *bool `json:"windowsDefenderEnabled,omitempty"`

	// macOS-specific posture check information

	MacOSSIPEnabled          *bool `json:"macosSipEnabled,omitempty"`
	MacOSGatekeeperEnabled   *bool `json:"macosGatekeeperEnabled,omitempty"`
	MacOSFirewallStealthMode *bool `json:"macosFirewallStealthMode,omitempty"`

	// Linux-specific posture check information

	LinuxAppArmorEnabled *bool `json:"linuxAppArmorEnabled,omitempty"`
	LinuxSELinuxEnabled  *bool `json:"linuxSELinuxEnabled,omitempty"`
}

func (p *PostureChecks) ToMap() map[string]any {
	b, err := json.Marshal(p)
	if err != nil {
		return map[string]any{}
	}

	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]any{}
	}

	return m
}

// maxMissedReads is how many times in a row a check may fail to be read before its
// last value is dropped. The server disconnects a device whose check can't be
// read, so one failed read must not be reported.
const maxMissedReads = 5

// PostureTracker reads the posture checks repeatedly while connected.
type PostureTracker struct {
	last   map[string]any
	missed map[string]int
}

// NewPostureTracker starts from the values the client connected with.
func NewPostureTracker(initial map[string]any) *PostureTracker {
	return &PostureTracker{last: initial, missed: make(map[string]int)}
}

// Update takes newly read checks and returns what to report, and whether that
// changed.
func (t *PostureTracker) Update(checks *PostureChecks) (postures map[string]any, changed bool) {
	next := checks.ToMap()
	merged := maps.Clone(next)
	for key := range next {
		delete(t.missed, key)
	}
	for key, value := range t.last {
		if _, read := next[key]; read {
			continue
		}
		t.missed[key]++
		if t.missed[key] <= maxMissedReads {
			merged[key] = value
		}
	}
	changed = !maps.Equal(merged, t.last)
	t.last = merged
	return merged, changed
}

func formatDeviceName(osName string, isLaptop bool) string {
	if isLaptop {
		return osName + " Laptop"
	}
	return osName + " Desktop"
}
