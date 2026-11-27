package sshconn

import (
	"context"
	"io"
	"os"
	"strings"

	"sshclient/internal/platform/localipc"
)

func dialAgent(ctx context.Context) (io.ReadWriteCloser, error) {
	const prefix = `\\.\pipe\`
	endpoint := os.Getenv("SSH_AUTH_SOCK")
	// Unix-style values inherited from Git Bash still use the OpenSSH default.
	if len(endpoint) <= len(prefix) || !strings.EqualFold(endpoint[:len(prefix)], prefix) {
		endpoint = prefix + "openssh-ssh-agent"
	}
	return localipc.DialEndpoint(ctx, endpoint)
}
