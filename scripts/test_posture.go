package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/fosrl/cli/internal/fingerprint"
)

func main() {
	fmt.Println("=== Posture Checks ===")
	fmt.Println()

	postures := fingerprint.GatherPostureChecks()

	// Print in a readable format
	fmt.Println("Platform-agnostic checks:")
	fmt.Printf("  Biometrics Enabled:  %v\n", state(postures.BiometricsEnabled))
	fmt.Printf("  Disk Encrypted:      %v\n", state(postures.DiskEncrypted))
	fmt.Printf("  Firewall Enabled:    %v\n", state(postures.FirewallEnabled))
	fmt.Printf("  Auto Updates:        %v\n", state(postures.AutoUpdatesEnabled))
	fmt.Printf("  TPM Available:       %v\n", state(postures.TpmAvailable))
	fmt.Println()

	fmt.Println("macOS-specific checks:")
	fmt.Printf("  SIP Enabled:         %v\n", state(postures.MacOSSIPEnabled))
	fmt.Printf("  Gatekeeper Enabled:  %v\n", state(postures.MacOSGatekeeperEnabled))
	fmt.Printf("  Firewall Stealth:    %v\n", state(postures.MacOSFirewallStealthMode))
	fmt.Println()

	// Also print as JSON for easy inspection
	fmt.Println("=== JSON Output ===")
	jsonData, err := json.MarshalIndent(postures, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error marshaling JSON: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(string(jsonData))
}

// state describes a check, which is nil when it couldn't be read.
func state(check *bool) string {
	if check == nil {
		return "couldn't be read"
	}
	return fmt.Sprint(*check)
}
