package vaultmodel

import (
	"errors"
	"strings"

	"sshclient/internal/shared/connectcfg"
)

// SavedRoute is encrypted with the vault. Only RouteSummary leaves the broker.
// Keepalive remains a property of each connection, not of a shared route.
type SavedRoute struct {
	ID    string           `json:"id"`
	Name  string           `json:"name"`
	Proxy connectcfg.Proxy `json:"proxy,omitzero"`
	Relay string           `json:"relay,omitempty"`
}

type RouteSummary struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Proxy       connectcfg.Proxy `json:"proxy,omitzero"`
	Relay       string           `json:"relay,omitempty"`
	HasPassword bool             `json:"hasPassword,omitempty"`
	References  int              `json:"references,omitempty"`
}

func (r SavedRoute) Validate() error {
	if r.ID == "" || len(r.ID) > 128 || strings.ContainsAny(r.ID, "\x00\r\n") {
		return errors.New("线路 ID 无效")
	}
	if strings.TrimSpace(r.Name) == "" || len(r.Name) > 128 || strings.ContainsAny(r.Name, "\x00\r\n") {
		return errors.New("线路名称无效")
	}
	if r.Relay == "" && (r.Proxy.Mode == "" || r.Proxy.Mode == "none") {
		return errors.New("请选择代理类型或 SSH 跳板机")
	}
	return (connectcfg.Network{Proxy: r.Proxy, Relay: r.Relay}).Validate()
}
