package desktop

import (
	"context"
	"errors"

	"sshclient/internal/core/vault"
	"sshclient/internal/model/connectcfg"
)

func protocolDisplayLabel(proto string) string {
	switch proto {
	case "ftp":
		return "FTP"
	case "ftpes":
		return "FTPS (显式 TLS)"
	case "ftps":
		return "FTPS (隐式 TLS)"
	default:
		return "SSH"
	}
}

func protocolShortTag(proto string) string {
	switch proto {
	case "ftp":
		return "FTP"
	case "ftpes", "ftps":
		return "FTPS"
	default:
		return "SSH"
	}
}

func (a *app) summaryByID(id string) (vault.Summary, bool) {
	for _, d := range a.connections {
		if d.ID == id {
			return d, true
		}
	}
	return vault.Summary{}, false
}

func (a *app) isFTPHost(id string) bool {
	d, ok := a.summaryByID(id)
	return ok && d.IsFTP()
}

// openHostConnection routes double-click / Enter / connect actions transparently
// by protocol: SSH opens a terminal tab, while FTP/FTPS opens the file manager
// directly on that connection.
func (a *app) openHostConnection(host string, force bool, route ...connectcfg.RouteSelection) {
	if a.isFTPHost(host) {
		a.openFTPFiles(host, route...)
		return
	}
	a.openShellForHostAfter(host, force, nil, route...)
}

func (a *app) openFTPFiles(host string, route ...connectcfg.RouteSelection) {
	if host == "" {
		a.status = tr(nil, "请先选择连接")
		return
	}
	if _, err := a.unlockedOwner(); err != nil {
		a.status = err.Error()
		return
	}
	var selection connectcfg.RouteSelection
	if len(route) > 0 {
		selection = route[0]
	}
	ctx, cancel := context.WithCancel(a.operationContext())
	openReady := func() {
		cancel()
		a.ensureFileLayout()
		a.openFileTab()
		pane := a.primaryFilePane
		if pane == nil {
			panes := a.fileLayout.panes()
			if len(panes) > 0 {
				pane = panes[0]
			}
		}
		if pane != nil {
			pane.follow = false
			pane.endpoint = host
			pane.route = selection
			b := pane.browser()
			delete(b.loadError, b.dir)
			a.activeFilePane = pane
			a.page = 1
			a.loadDirectory(pane, b.dir, true)
		}
		a.invalidateWindows()
	}
	openFailed := func(err error) {
		cancel()
		if err != nil && !errors.Is(err, context.Canceled) {
			a.status = connectionError(err)
			a.invalidateWindows()
		}
	}
	a.ensureConnectionTrusted(ctx, host, selection, openReady, openFailed)
}
