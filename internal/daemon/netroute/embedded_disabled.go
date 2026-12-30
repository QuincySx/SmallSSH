//go:build !with_proxy_core

package netroute

import (
	"context"
	"errors"
	"net"

	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/proxyconfig"
)

func dialEmbedded(context.Context, string, connectcfg.Proxy) (net.Conn, error) {
	return nil, errors.New(proxyconfig.CoreRequiredMessage)
}
