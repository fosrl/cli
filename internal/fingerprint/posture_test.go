package fingerprint

import (
	"maps"
	"testing"
)

func TestPostureTracker(t *testing.T) {
	on, off := true, false
	tracker := NewPostureTracker(map[string]any{"firewallEnabled": true, "diskEncrypted": true})

	if _, changed := tracker.Update(&PostureChecks{FirewallEnabled: &on, DiskEncrypted: &on}); changed {
		t.Fatal("reported a change when nothing changed")
	}
	for i := range maxMissedReads {
		if _, changed := tracker.Update(&PostureChecks{DiskEncrypted: &on}); changed {
			t.Fatalf("reported a change after %d failed reads", i+1)
		}
	}
	got, changed := tracker.Update(&PostureChecks{DiskEncrypted: &on})
	if !changed || !maps.Equal(got, map[string]any{"diskEncrypted": true}) {
		t.Fatalf("after too many failed reads: got %v, changed %v", got, changed)
	}
	got, changed = tracker.Update(&PostureChecks{FirewallEnabled: &off, DiskEncrypted: &on})
	if !changed || got["firewallEnabled"] != false {
		t.Fatalf("firewall turned off: got %v, changed %v", got, changed)
	}
}
