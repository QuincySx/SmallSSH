//go:build darwin

package netroute

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
)

func annotateLocalNetworkError(target string, err error) error {
	if err == nil || !errors.Is(err, syscall.EHOSTUNREACH) {
		return err
	}
	host, _, splitErr := net.SplitHostPort(target)
	if splitErr != nil {
		return err
	}
	addr, parseErr := netip.ParseAddr(host)
	if parseErr != nil || (!addr.IsPrivate() && !addr.IsLinkLocalUnicast()) {
		return err
	}
	return fmt.Errorf("%w（macOS 可能拦截了本地网络访问，请检查“系统设置 → 隐私与安全性 → 本地网络”中的 SmallSSH 权限与“登录项与扩展”后台状态）", err)
}
