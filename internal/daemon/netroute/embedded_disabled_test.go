//go:build !with_proxy_core

package netroute

import (
	"context"
	"net"
	"testing"

	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/proxyconfig"
)

func TestWithoutProxyCoreRefusesEveryEmbeddedRoute(t *testing.T) {
	// A direct fallback would succeed against this reachable destination.
	target := proxyFixture(t, func(net.Conn) {})
	nodes, err := proxyconfig.Import(`[
		{"type":"shadowsocks","server":"proxy.invalid","server_port":443,"method":"aes-128-gcm","password":"fixture"},
		{"type":"snell","server":"proxy.invalid","server_port":443,"version":5,"psk":"fixture"},
		{"type":"vless","server":"proxy.invalid","server_port":443,"uuid":"aabbccdd-eeff-4100-8200-112233445566","tls":{"enabled":true}},
		{"type":"anytls","server":"proxy.invalid","server_port":443,"password":"fixture","tls":{"enabled":true}},
		{"type":"hysteria2","server":"proxy.invalid","server_port":443,"password":"fixture","tls":{"enabled":true}}
	]`)
	if err != nil || len(nodes) != 5 {
		t.Fatalf("read saved protocols: %d, %v", len(nodes), err)
	}
	for _, n := range nodes {
		p := connectcfg.Proxy{Mode: n.Kind, Address: n.Address, Config: n.Config, Password: n.Secret}
		conn, err := Dial(context.Background(), target, p)
		if conn != nil {
			conn.Close()
			t.Fatalf("%s connected without a core", n.Kind)
		}
		if err == nil || err.Error() != proxyconfig.CoreRequiredMessage {
			t.Fatalf("%s: %v", n.Kind, err)
		}
	}
}
