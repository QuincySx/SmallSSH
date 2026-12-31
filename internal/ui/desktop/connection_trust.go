package desktop

import (
	"github.com/egoist/mygo/ui"
	"sshclient/docs/design"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/sshdata"
	"sshclient/internal/shared/protocol"
	"sshclient/internal/ui/desktop/components"
)

type identityFingerprint struct {
	label, value string
}

// Keep the fingerprint separate from its caption so a selection can be
// compared verbatim. Only the review scrolls, never the decision buttons.
func (p *promptState) fingerprintReview(c *ui.Context) {
	ui.Scroll(c).FillWidth().MinHeight(0).Shrink(1).Children(func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			if p.danger {
				ui.Text(c, tr(c, "服务器返回的指纹与已保存的不同，已阻止登录。")).FillWidth().FontSize(13).TextColor(c.Theme().Danger)
			}
			size, inset := design.TypeSize("type-path"), float32(8)
			if width, _ := c.Size(); p.width > 0 && width < p.width+32 {
				size, inset = design.TypeSize("type-review-hint"), 4
			}
			for _, fp := range p.fingerprints {
				ui.Column(c).FillWidth().Padding(8, inset).Gap(4).Radius(8).
					Background(ui.Hex(design.Color(c.Theme().Dark, "color-subtle"))).Border(1, c.Theme().Border).Children(func() {
					ui.Text(c, tr(c, fp.label)).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
					reviewLiteral(c, reviewText(fp.value)).FillWidth().FontSize(size).Selectable()
				})
			}
			if p.message != "" {
				ui.Text(c, p.message).FillWidth().FontSize(13)
			}
		})
	})
}

func (a *app) showHostIdentityPrompt(target vault.Summary, identity sshdata.HostIdentity, accept func(), canceled ...func()) {
	label := "服务器指纹"
	if target.IsFTP() {
		label = "FTPS 证书指纹"
	}
	a.ask(tr(nil, "首次连接"), target.User+"@"+targetID(target.Host, target.Port), "", "", "", tr(nil, "信任指纹并连接"), func(string) { accept() })
	a.prompt.fingerprints = []identityFingerprint{{label, identity.Fingerprint}}
	a.prompt.size = components.DialogSmall
	if len(canceled) > 0 {
		a.prompt.cancel = canceled[0]
	}
}

func (a *app) showChangedIdentityPrompt(target, old, next string, confirm func(string)) {
	a.ask(tr(nil, "服务器指纹已变化"), target, tr(nil, "保存新指纹会替换这条服务器的旧记录；只有确认服务器确实换过密钥时才保存。"), "", "", tr(nil, "保存新指纹并连接"), confirm)
	a.prompt.fingerprints = []identityFingerprint{{"已保存的指纹", old}, {"服务器返回的新指纹", next}}
	a.prompt.danger = true
	a.prompt.size = components.DialogSmall
}

func (a *app) showBrokerPairingPrompt(pin string, confirm func(string)) {
	a.ask(tr(nil, "信任此本机代理？"), "", tr(nil, "只更新当前用户的代理身份信任，不授予服务器访问权限。已有不同身份的配对会被替换。"), "", "", tr(nil, "确认配对"), confirm)
	a.prompt.fingerprints = []identityFingerprint{{"代理公钥指纹", pin}}
	a.prompt.width = design.Length("size-pairing-dialog")
}

func hostIdentityQuery(target vault.Summary, route connectcfg.RouteSelection) protocol.Message {
	query := protocol.Message{Action: "probeHost", ID: target.ID, Target: target.Host, Port: target.Port, Protocol: target.Protocol}
	if route.Mode == "session" || route.Mode == "tunnel" {
		query.ConnectionRoute = &route
	} else if route.Temporary() {
		network := route.Apply(target.Network)
		query.Network = &network
	}
	return query
}
