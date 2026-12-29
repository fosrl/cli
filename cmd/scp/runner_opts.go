package scp

import sshcmd "github.com/fosrl/cli/cmd/ssh"

type RunOpts struct {
	User          string
	Hostname      string
	Port          int
	PrivateKeyPEM string
	Certificate   string
	ResourceID    string
	Passthrough   sshcmd.SSHPassthrough
	// LegacyProtocol passes -O to scp(1). RunExec clears it when the scp
	// binary doesn't know the flag.
	LegacyProtocol bool
}
