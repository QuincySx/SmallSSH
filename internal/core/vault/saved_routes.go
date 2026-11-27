package vault

import (
	"errors"

	"sshclient/internal/shared/connectcfg"
	"sshclient/internal/shared/proxyconfig"
)

func (s *Session) Routes() []RouteSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	out := make([]RouteSummary, 0, len(s.routes))
	for _, r := range s.routes {
		summary := RouteSummary{ID: r.ID, Name: r.Name, Proxy: r.Proxy.Public(), Relay: r.Relay, HasPassword: r.Proxy.Password != ""}
		for _, p := range s.profiles {
			if p.Network.RouteID == r.ID {
				summary.References++
			}
		}
		out = append(out, summary)
	}
	return out
}

// SaveRoute publishes only after the encrypted write succeeds. Deleting a route
// in use is refused, rather than turning any connection into a direct dial.
func (s *Session) SaveRoute(file string, value SavedRoute, keepPassword, remove bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrUnlock
	}
	values := append([]SavedRoute(nil), s.routes...)
	index := -1
	for i, r := range values {
		if r.ID == value.ID {
			index = i
			break
		}
	}
	if remove {
		if index < 0 {
			return errors.New("线路不存在")
		}
		for _, p := range s.profiles {
			if p.Network.RouteID == value.ID {
				return errors.New("线路仍被连接引用，请先更换这些连接的线路")
			}
		}
		values = append(values[:index], values[index+1:]...)
	} else {
		if keepPassword {
			if index < 0 {
				return errors.New("原线路不存在，无法保留代理密码")
			}
			if value.Proxy.Public() != values[index].Proxy.Public() {
				return errors.New("更换线路协议、地址、用户或节点配置时需重新提供节点凭据")
			}
			value.Proxy.Password = values[index].Proxy.Password
		}
		if err := value.Validate(); err != nil {
			return err
		}
		if proxyconfig.Supported(value.Proxy.Mode) {
			if _, err := proxyconfig.Outbound(value.Proxy.Mode, value.Proxy.Address, value.Proxy.Config, value.Proxy.Password, true); err != nil {
				return err
			}
		}
		if index < 0 {
			if len(values) >= 128 {
				return errors.New("已保存线路最多 128 条")
			}
			values = append(values, value)
		} else {
			values[index] = value
		}
		if _, err := resolveRoute(Profile{Network: connectcfg.Network{RouteID: value.ID}}, s.profiles, values); err != nil {
			return err
		}
		if err := validateRouteChanges(s.profiles, values, s.profiles, s.routes); err != nil {
			return err
		}
	}
	copy := &Session{header: s.header, key: s.key, routes: values, profiles: s.profiles, snippets: s.snippets, notes: s.notes, auditHead: s.auditHead}
	if err := Save(file, copy, false); err != nil {
		return err
	}
	s.routes = values
	return nil
}
