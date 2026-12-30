package fingerprint

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const commandTimeout = 5 * time.Second

// kernelFlag reports whether path holds the value on. A missing file means the
// kernel doesn't have the feature loaded.
func kernelFlag(path, on string) *bool {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return new(false)
	}
	if err != nil {
		return nil
	}
	return new(strings.TrimSpace(string(b)) == on)
}

// rootFilesystemEncrypted reports whether / sits on a dm-crypt (LUKS) device,
// following device-mapper and LVM layers down through /sys/class/block. It is
// nil when / has no block device to follow, e.g. on ZFS.
func rootFilesystemEncrypted() *bool {
	var st unix.Stat_t
	if err := unix.Stat("/", &st); err != nil {
		return nil
	}
	dev := blockDeviceName(unix.Major(st.Dev), unix.Minor(st.Dev))
	if dev == "" {
		// Btrfs and other filesystems report a virtual device; fall back to
		// the source in the mount table.
		dev = rootMountSourceDevice()
	}
	if dev == "" {
		return nil
	}
	return new(blockDeviceEncrypted(dev, 0))
}

func blockDeviceName(major, minor uint32) string {
	link, err := os.Readlink("/sys/dev/block/" + strconv.FormatUint(uint64(major), 10) + ":" + strconv.FormatUint(uint64(minor), 10))
	if err != nil {
		return ""
	}
	return filepath.Base(link)
}

func rootMountSourceDevice() string {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		// Fields: id parent major:minor root mountpoint ... - fstype source options
		pre, post, ok := strings.Cut(scanner.Text(), " - ")
		fields := strings.Fields(pre)
		if !ok || len(fields) < 5 || fields[4] != "/" {
			continue
		}
		after := strings.Fields(post)
		if len(after) < 2 {
			return ""
		}
		resolved, err := filepath.EvalSymlinks(after[1])
		if err != nil || !strings.HasPrefix(resolved, "/dev/") {
			return ""
		}
		return filepath.Base(resolved)
	}
	return ""
}

func blockDeviceEncrypted(dev string, depth int) bool {
	if depth > 8 {
		return false
	}
	base := filepath.Join("/sys/class/block", dev)
	if strings.HasPrefix(readFileAndTrim(filepath.Join(base, "dm", "uuid")), "CRYPT-") {
		return true
	}
	// A partition's holder chain starts at its parent disk's entry, but its
	// slaves are listed on the partition itself.
	slaves, _ := os.ReadDir(filepath.Join(base, "slaves"))
	for _, s := range slaves {
		if blockDeviceEncrypted(s.Name(), depth+1) {
			return true
		}
	}
	return false
}

// firewallEnabled uses the same checks as the Linux desktop app: an active
// ufw or firewalld, or any nftables or iptables rules. It is nil when none of
// them is on but one couldn't be read.
func firewallEnabled() *bool {
	unread := false
	for _, check := range []struct {
		name string
		args []string
		on   func(string) bool
	}{
		{"ufw", []string{"status"}, func(out string) bool {
			return strings.Contains(strings.ToLower(out), "status: active")
		}},
		{"firewall-cmd", []string{"--state"}, func(out string) bool { return strings.TrimSpace(out) == "running" }},
		{"nft", []string{"list", "ruleset"}, nftRulesetInUse},
		{"iptables", []string{"-S"}, func(out string) bool {
			return strings.HasPrefix(out, "-A") || strings.Contains(out, "\n-A")
		}},
	} {
		out, installed, err := runCommand(check.name, check.args...)
		if !installed {
			continue
		}
		if err != nil {
			unread = true
			continue
		}
		if check.on(out) {
			return new(true)
		}
	}
	if unread {
		return nil
	}
	return new(false)
}

// olmNftTable is the table olm adds while it routes a subnet. It isn't a
// firewall, and must not make this check pass once connected.
const olmNftTable = "table ip olm_subnet_router "

// nftRulesetInUse reports whether "nft list ruleset" shows any table but olm's.
func nftRulesetInUse(out string) bool {
	for line := range strings.Lines(out) {
		if strings.HasPrefix(line, "table ") && !strings.HasPrefix(line, olmNftTable) {
			return true
		}
	}
	return false
}

// firewalldNotRunning is what "firewall-cmd --state" exits with when it isn't.
const firewalldNotRunning = 252

func runCommand(name string, args ...string) (out string, installed bool, err error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	b, err := exec.CommandContext(ctx, path, args...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == firewalldNotRunning {
		err = nil
	}
	return string(b), true, err
}
