package fingerprint

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

func GatherFingerprintInfo() *Fingerprint {
	var username string
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		username = sudoUser
	} else if user, err := user.Current(); err == nil {
		username = user.Username
	} else if u := os.Getenv("USER"); u != "" {
		username = u
	}

	hostname, _ := os.Hostname()

	var osVersion string
	if output, err := exec.Command("sw_vers", "-productVersion").CombinedOutput(); err == nil {
		osVersion = strings.TrimSpace(string(output))
	}

	var kernelVersion string
	if output, err := exec.Command("uname", "-r").CombinedOutput(); err == nil {
		kernelVersion = strings.TrimSpace(string(output))
	}

	var architecture string
	if output, err := exec.Command("uname", "-m").CombinedOutput(); err == nil {
		architecture = strings.TrimSpace(string(output))
	}

	var deviceModel, serialNumber string

	systemProfilerOutput := RunMacOSSystemProfiler()
	if systemProfilerOutput != nil {
		deviceModel = systemProfilerOutput.MachineModel
		serialNumber = systemProfilerOutput.SerialNumber
	}

	platformFingerprint := computePlatformFingerprint(systemProfilerOutput)

	return &Fingerprint{
		Username:            username,
		Hostname:            hostname,
		Platform:            "macos",
		OSVersion:           osVersion,
		KernelVersion:       kernelVersion,
		Architecture:        architecture,
		DeviceModel:         deviceModel,
		SerialNumber:        serialNumber,
		PlatformFingerprint: platformFingerprint,
	}
}

// GatherPostureChecks reads the same settings, the same way, as the Mac app. It
// runs every minute while connected, so it must stay cheap: no system_profiler.
func GatherPostureChecks() *PostureChecks {
	checks := &PostureChecks{
		// T2 and secure facilities are always available on macOS
		TpmAvailable: new(true),
	}

	const firewallTool = "/usr/libexec/ApplicationFirewall/socketfilterfw"
	var wg sync.WaitGroup
	wg.Go(func() { checks.BiometricsEnabled = biometricsEnabled() })
	wg.Go(func() { checks.AutoUpdatesEnabled = autoUpdatesEnabled() })
	wg.Go(func() {
		checks.DiskEncrypted = stateOf(commandOutput("fdesetup", "status"),
			[]string{"filevault is on"}, []string{"filevault is off"})
	})
	wg.Go(func() {
		// "Firewall is enabled. (State = 1)", or "Firewall is blocking all
		// non-essential incoming connections. (State = 2)" with "Block all incoming
		// connections" on.
		checks.FirewallEnabled = stateOf(commandOutput(firewallTool, "--getglobalstate"),
			[]string{"is enabled", "is blocking all"}, []string{"is disabled"})
	})
	wg.Go(func() {
		checks.MacOSFirewallStealthMode = stateOf(commandOutput(firewallTool, "--getstealthmode"),
			[]string{"stealth mode is on", "stealth mode enabled"},
			[]string{"stealth mode is off", "stealth mode disabled"})
	})
	wg.Go(func() {
		// A custom configuration means that some of its protections are off.
		checks.MacOSSIPEnabled = stateOf(commandOutput("csrutil", "status"),
			[]string{"status: enabled"}, []string{"status: disabled", "custom configuration"})
	})
	wg.Go(func() {
		checks.MacOSGatekeeperEnabled = stateOf(commandOutput("spctl", "--status"),
			[]string{"assessments enabled"}, []string{"assessments disabled"})
	})
	wg.Wait()
	return checks
}

const commandTimeout = 5 * time.Second

// commandOutput returns what a command printed, including when it failed: some of
// these tools exit with an error to say that a setting is off.
func commandOutput(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	output, _ := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(output)
}

// stateOf reads a tool's status output. It is nil when the output says neither,
// e.g. because the tool failed. Off wins: "custom configuration" can appear next
// to an "enabled" line.
func stateOf(output string, on, off []string) *bool {
	output = strings.ToLower(output)
	contains := func(text string) bool { return strings.Contains(output, text) }
	if slices.ContainsFunc(off, contains) {
		return new(false)
	}
	if slices.ContainsFunc(on, contains) {
		return new(true)
	}
	return nil
}

func biometricsEnabled() *bool {
	// When running as root (via sudo), bioutil checks root's biometrics, not the
	// original user's.
	var output string
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		output = commandOutput("sudo", "-n", "-u", sudoUser, "bioutil", "-r")
	} else {
		output = commandOutput("bioutil", "-r")
	}
	matches := biometricsRegex.FindStringSubmatch(output)
	if matches == nil {
		return nil
	}
	return new(strings.Trim(matches[1], "0") != "")
}

var biometricsRegex = regexp.MustCompile(`Biometrics for unlock:\s*(\d+)`)

func autoUpdatesEnabled() *bool {
	// Settings from a configuration profile win over the ones made on this Mac.
	return autoUpdatesFrom(
		commandOutput("defaults", "read", "/Library/Managed Preferences/com.apple.SoftwareUpdate.plist"),
		commandOutput("defaults", "read", "/Library/Preferences/com.apple.SoftwareUpdate.plist"),
	)
}

var updateSettingRegex = regexp.MustCompile(`(?m)^    (\w+) = (\d+);$`)

// autoUpdatesFrom takes the output of "defaults read" for each place the settings
// can come from; the first that has a setting wins. A setting that is off wins
// over one that is missing, which makes the result nil.
func autoUpdatesFrom(outputs ...string) *bool {
	values := make(map[string]string)
	for _, output := range outputs {
		for _, match := range updateSettingRegex.FindAllStringSubmatch(output, -1) {
			if _, ok := values[match[1]]; !ok {
				values[match[1]] = match[2]
			}
		}
	}
	missing := false
	for _, key := range []string{"AutomaticDownload", "AutomaticallyInstallMacOSUpdates", "ConfigDataInstall", "CriticalUpdateInstall"} {
		value, ok := values[key]
		if !ok {
			missing = true
		} else if value == "0" {
			return new(false)
		}
	}
	if missing {
		return nil
	}
	return new(true)
}

func computePlatformFingerprint(hw *SPHardwareOutput) string {
	if hw == nil {
		return ""
	}

	var parts []string

	parts = append(parts, runtime.GOOS, runtime.GOARCH)

	if hw.MachineModel != "" {
		parts = append(parts, normalize(hw.MachineModel))
	}

	if hw.SerialNumber != "" {
		parts = append(parts, normalize(hw.SerialNumber))
	}

	if hw.PlatformUUID != "" {
		parts = append(parts, normalize(hw.PlatformUUID))
	}

	raw := strings.Join(parts, "|")
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

func normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.Join(strings.Fields(s), " ")
}

type SPHardwareOutput struct {
	MachineName  string `json:"machine_name"`
	SerialNumber string `json:"serial_number"`
	MachineModel string `json:"machine_model"`
	PlatformUUID string `json:"platform_UUID"`
}

// Run the system_profiler command on macOS and
// get the SPHardwareDataType.
// Returns nil if unsuccessful or on an unsupported
// platform.
func RunMacOSSystemProfiler() *SPHardwareOutput {
	type outerType struct {
		Output []SPHardwareOutput `json:"SPHardwareDataType"`
	}

	cmd := exec.Command("system_profiler", "SPHardwareDataType", "-json")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil
	}

	var jsonOutput outerType
	if err := json.Unmarshal(output, &jsonOutput); err != nil {
		return nil
	}

	if len(jsonOutput.Output) == 0 {
		return nil
	}
	return &jsonOutput.Output[0]
}

func GetDeviceName() string {
	hw := RunMacOSSystemProfiler()
	if hw == nil {
		return "macOS"
	}

	return hw.MachineName
}
