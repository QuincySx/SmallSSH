//go:build !windows

package sshconn

import (
	"context"
	"errors"
	"io"
	"os"

	"sshclient/internal/platform/localipc"
)

func dialAgent(ctx context.Context) (io.ReadWriteCloser, error) {
	p := os.Getenv("SSH_AUTH_SOCK")
	if p == "" {
		return nil, errors.New("未配置SSH代理")
	}
	return localipc.DialEndpoint(ctx, p)
}
