//go:build !with_proxy_core

package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/proxyconfig"
)

func TestWithoutProxyCoreSavedRouteChoicesAndExistingNode(t *testing.T) {
	h := newConnectionFlowHarness(t)
	a := h.a
	nodes, err := proxyconfig.Import("anytls://synthetic-proxy-core-fixture@proxy.invalid:443")
	if err != nil {
		t.Fatal(err)
	}
	n := nodes[0]
	p := connectcfg.Proxy{Mode: n.Kind, Address: n.Address, Config: n.Config, Password: n.Secret}
	route := vault.SavedRoute{ID: "imported", Name: "旧线路", Proxy: p}
	if err := h.server.OwnerVault().SaveRoute(broker.VaultPath(h.dir), route, false, false); err != nil {
		t.Fatal(err)
	}
	a.routes = h.server.OwnerVault().Routes()
	a.connection.section = connectionNetwork
	h.ui = ui.NewTester(func(c *ui.Context) { a.connectionView(c); a.promptView(c) }, 820, 950)
	h.click("默认线路选择")
	if h.ui.HasText(route.Name) {
		t.Fatal("unavailable node offered for a new connection")
	}
	h.ui.Key(0, ui.KeyEscape)
	for _, o := range a.tunnelRouteOptions() {
		if o.value == "saved:"+route.ID {
			t.Fatal("unavailable node offered for a new tunnel")
		}
	}
	h.click("新建并选用线路")
	if a.prompt.route.value.Proxy.Mode != "socks5" || h.ui.HasText("解析节点") {
		t.Fatal("new route did not default to basic proxy fields")
	}
	h.click("线路类型选择")
	if h.ui.HasText("导入代理") || !h.ui.HasText("HTTPS CONNECT") || !h.ui.HasText("SSH 跳板机") {
		t.Fatal("unexpected route types without proxy core", h.ui.Texts())
	}
	h.ui.Key(0, ui.KeyEscape)
	h.click("取消")

	a.form.Network.RouteID = route.ID
	h.ui.Frame()
	if !h.ui.HasText(route.Name) || !h.ui.HasText(proxyconfig.CoreRequiredMessage) {
		t.Fatal("existing selection lost its name or availability hint")
	}
	h.click("编辑所选线路")
	if !h.ui.HasText(n.Address) || !h.ui.HasText("AnyTLS") || h.ui.HasText("重新导入节点") || h.ui.HasText("synthetic-proxy-core-fixture") {
		t.Fatal("existing node preview is incorrect")
	}
	h.click("线路名称")
	h.ui.Type("改名")
	h.click("保存线路")
	h.wait(func() bool { return a.prompt.route == nil || !a.prompt.route.saving })
	resolved, err := h.server.OwnerVault().ResolveRoute(a.form)
	if a.prompt.route != nil || a.routes[0].Name == route.Name || err != nil || resolved[0].Network.Proxy != p || a.form.Network.RouteID != route.ID {
		t.Fatal("renaming without proxy core changed the saved node or its credentials", err)
	}
}
