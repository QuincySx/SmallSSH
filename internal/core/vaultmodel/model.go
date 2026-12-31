// Package vaultmodel holds the data types that connection profiles, saved
// routes, notes and trust changes are made of. They carry no storage or
// cryptography: the protocol, the frontends and the broker can describe a
// profile without linking the engine that encrypts it. Package vault keeps
// aliases for these names so existing callers are unaffected.
package vaultmodel

import (
	"fmt"

	"sshclient/internal/core/accesspolicy"
	"sshclient/internal/model/connectcfg"
)

type Profile struct {
	VNC         VNCSettings         `json:"vnc,omitzero"`
	Terminal    connectcfg.Terminal `json:"terminal,omitzero"`
	Network     connectcfg.Network  `json:"network,omitzero"`
	Hardware    connectcfg.Hardware `json:"hardware,omitzero"`
	Policy      accesspolicy.Policy `json:"automationPolicy,omitempty"`
	Protocol    string              `json:"protocol,omitempty"` // "", "ssh", "ftp", "ftpes", "ftps"
	Group       string              `json:"group,omitempty"`
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Host        string              `json:"host"`
	Port        int                 `json:"port"`
	User        string              `json:"user"`
	Fingerprint string              `json:"fingerprint"`
	// HostKeyAlgorithm is the key type the fingerprint belongs to. It is only a
	// preference for the next handshake; the fingerprint stays the trust anchor.
	HostKeyAlgorithm string `json:"hostKeyAlgorithm,omitempty"`
	AgentFingerprint string `json:"agentFingerprint,omitempty"`
	AgentSocket      string `json:"-"`    // resolved by the broker; never client-configured or persisted
	Auth             string `json:"auth"` // password, key, agent, managed, or pkcs11
	Password         string `json:"password,omitempty"`
	PrivateKey       string `json:"privateKey,omitempty"`
	KeyPassphrase    string `json:"keyPassphrase,omitempty"`
}

// A replacement is explicit; blank secret fields never silently erase stored
// credentials when an owner edits only connection metadata.
type ProfileChange struct {
	Profile             Profile `json:"profile"`
	KeepCredential      bool    `json:"keepCredential"`
	KeepProxyCredential bool    `json:"keepProxyCredential,omitempty"`
}

type Summary struct {
	Terminal         connectcfg.Terminal `json:"terminal,omitzero"`
	Network          connectcfg.Network  `json:"network,omitzero"`
	Hardware         connectcfg.Hardware `json:"hardware,omitzero"`
	Policy           accesspolicy.Policy `json:"automationPolicy,omitempty"`
	Protocol         string              `json:"protocol,omitempty"`
	ID               string              `json:"id"`
	Name             string              `json:"name"`
	Group            string              `json:"group"`
	Host             string              `json:"host"`
	Port             int                 `json:"port"`
	User             string              `json:"user"`
	Auth             string              `json:"auth"`
	Fingerprint      string              `json:"fingerprint"`
	HostKeyAlgorithm string              `json:"hostKeyAlgorithm,omitempty"`
	AgentFingerprint string              `json:"agentFingerprint,omitempty"`
}

func (p Profile) String() string { return fmt.Sprintf("%s (%s@%s:%d)", p.Name, p.User, p.Host, p.Port) }

// EffectiveProtocol normalizes an empty protocol to "ssh".
func EffectiveProtocol(proto string) string {
	if proto == "" {
		return "ssh"
	}
	return proto
}

// ValidProtocol reports whether proto is a supported connection protocol.
func ValidProtocol(proto string) bool {
	switch proto {
	case "", "ssh", "ftp", "ftpes", "ftps":
		return true
	default:
		return false
	}
}

// IsFTPProtocol reports whether proto uses FTP or FTPS transport.
func IsFTPProtocol(proto string) bool {
	return proto == "ftp" || proto == "ftpes" || proto == "ftps"
}

// DefaultPortForProtocol returns the standard TCP port for proto.
func DefaultPortForProtocol(proto string) int {
	switch proto {
	case "ftp", "ftpes":
		return 21
	case "ftps":
		return 990
	default:
		return 22
	}
}

func (p Profile) EffectiveProtocol() string { return EffectiveProtocol(p.Protocol) }
func (p Profile) IsFTP() bool               { return IsFTPProtocol(p.Protocol) }
func (p Profile) UsesFTPTLS() bool          { return p.Protocol == "ftpes" || p.Protocol == "ftps" }
func (p Profile) NeedsFingerprint() bool    { return p.Protocol != "ftp" }

func (s Summary) EffectiveProtocol() string { return EffectiveProtocol(s.Protocol) }
func (s Summary) IsFTP() bool               { return IsFTPProtocol(s.Protocol) }
func (s Summary) UsesFTPTLS() bool          { return s.Protocol == "ftpes" || s.Protocol == "ftps" }
func (s Summary) NeedsFingerprint() bool    { return s.Protocol != "ftp" }
