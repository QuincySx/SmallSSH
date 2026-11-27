// Package vaultmodel holds the data types that connection profiles, saved
// routes, notes and trust changes are made of. They carry no storage or
// cryptography: the protocol, the frontends and the broker can describe a
// profile without linking the engine that encrypts it. Package vault keeps
// aliases for these names so existing callers are unaffected.
package vaultmodel

import (
	"fmt"

	"sshclient/internal/core/accesspolicy"
	"sshclient/internal/shared/connectcfg"
)

type Profile struct {
	VNC         VNCSettings         `json:"vnc,omitzero"`
	Terminal    connectcfg.Terminal `json:"terminal,omitzero"`
	Network     connectcfg.Network  `json:"network,omitzero"`
	Hardware    connectcfg.Hardware `json:"hardware,omitzero"`
	Policy      accesspolicy.Policy `json:"automationPolicy,omitempty"`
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
