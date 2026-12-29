package scp

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// legacyProtocolFlag makes scp(1) use the original SCP protocol, which runs
// scp on the remote host, instead of SFTP.
const legacyProtocolFlag = "-O"

const legacyProbeTimeout = 5 * time.Second

// extractLegacyFlag removes -O from the options in front of the operands and
// reports whether it was there. It has to run before the args are parsed as ssh
// options, because ssh's own -O takes a value and would swallow the source
// operand.
func extractLegacyFlag(args []string) (rest []string, found bool) {
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" || a == "-" || !strings.HasPrefix(a, "-") {
			break
		}
		if a == legacyProtocolFlag {
			found = true
			i++
			continue
		}
		end := i + 1 + scpFlagExtras(a, args, i)
		rest = append(rest, args[i:end]...)
		i = end
	}
	return append(rest, args[i:]...), found
}

// supportsLegacyFlag reports whether the scp binary knows -O. Versions that
// don't know it already use the SCP protocol by default and exit with an error
// when they are given the flag.
func supportsLegacyFlag(scpPath string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), legacyProbeTimeout)
	defer cancel()
	// Without operands scp prints its usage and exits.
	out, _ := exec.CommandContext(ctx, scpPath, legacyProtocolFlag).CombinedOutput()
	return !rejectsLegacyFlag(string(out))
}

func rejectsLegacyFlag(output string) bool {
	output = strings.ToLower(output)
	for _, msg := range []string{"unknown option", "illegal option", "invalid option", "unrecognized option"} {
		if strings.Contains(output, msg) {
			return true
		}
	}
	return false
}
