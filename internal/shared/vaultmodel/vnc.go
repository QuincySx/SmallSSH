package vaultmodel

import (
	"errors"
	"strings"
	"unicode/utf8"

	"sshclient/internal/shared/connectcfg"
)

// VNCSettings is owner-only encrypted connection data, never a public summary.
// Address and Mode bind the password to the exact VNC destination and path.
type VNCSettings struct {
	Address  string `json:"address,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

func (v VNCSettings) Validate() error {
	if v == (VNCSettings{}) {
		return nil
	}
	if connectcfg.Address(v.Address, false) != nil || (v.Mode != "direct" && v.Mode != "ssh") {
		return errors.New("VNC 目标或连接方式无效")
	}
	if len(v.Username) > 2048 || len(v.Password) > 2048 || !utf8.ValidString(v.Username+v.Password) || strings.ContainsRune(v.Username+v.Password, 0) {
		return errors.New("VNC 登录信息无效或过长")
	}
	return nil
}
