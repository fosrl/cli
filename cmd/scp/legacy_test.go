package scp

import (
	"reflect"
	"slices"
	"testing"

	sshcmd "github.com/fosrl/cli/cmd/ssh"
)

func TestExtractLegacyFlag(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		rest  []string
		found bool
	}{
		{"absent", []string{"-r", "a", "h:b"}, []string{"-r", "a", "h:b"}, false},
		{"first", []string{"-O", "a", "h:b"}, []string{"a", "h:b"}, true},
		{"between options", []string{"-r", "-O", "-l", "100", "a", "h:b"}, []string{"-r", "-l", "100", "a", "h:b"}, true},
		{"option value", []string{"-i", "-O", "a", "h:b"}, []string{"-i", "-O", "a", "h:b"}, false},
		{"after --", []string{"--", "-O", "h:b"}, []string{"--", "-O", "h:b"}, false},
		{"operand", []string{"a", "-O"}, []string{"a", "-O"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rest, found := extractLegacyFlag(tt.args)
			if !reflect.DeepEqual(rest, tt.rest) || found != tt.found {
				t.Fatalf("got %v, %v; want %v, %v", rest, found, tt.rest, tt.found)
			}
		})
	}
}

func TestBuildExecSCPArgsLegacyProtocol(t *testing.T) {
	opts := RunOpts{
		User: "alice", Hostname: "10.0.0.5", ResourceID: "box",
		Passthrough: sshcmd.SSHPassthrough{Options: []string{"-r"}, RemoteCommand: []string{"dir", "box:/tmp"}},
	}
	if args := buildExecSCPArgs("scp", opts, "", ""); slices.Contains(args, "-O") {
		t.Fatalf("unexpected -O in %v", args)
	}
	opts.LegacyProtocol = true
	args := buildExecSCPArgs("scp", opts, "", "")
	if want := []string{"-O", "-r", "dir", "alice@10.0.0.5:/tmp"}; !reflect.DeepEqual(args[len(args)-4:], want) {
		t.Fatalf("got %v, want it to end with %v", args, want)
	}
}

func TestRejectsLegacyFlag(t *testing.T) {
	if !rejectsLegacyFlag("unknown option -- O\nusage: scp [-346BCpqrTv] [-c cipher]") {
		t.Error("an scp without -O must be detected")
	}
	if rejectsLegacyFlag("usage: scp [-346ABCOpqRrsTv] [-c cipher]") {
		t.Error("an scp with -O must be accepted")
	}
}
