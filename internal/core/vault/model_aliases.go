package vault

import "sshclient/internal/core/vaultmodel"

// The data types live in package vaultmodel so that the protocol and the
// frontends need not link the engine that stores them. These aliases keep the
// vault.Profile spelling valid for every existing caller.
type (
	Profile             = vaultmodel.Profile
	ProfileChange       = vaultmodel.ProfileChange
	Summary             = vaultmodel.Summary
	VNCSettings         = vaultmodel.VNCSettings
	SavedRoute          = vaultmodel.SavedRoute
	RouteSummary        = vaultmodel.RouteSummary
	ServerNote          = vaultmodel.ServerNote
	ConnectionPlacement = vaultmodel.ConnectionPlacement
	ConnectionOrder     = vaultmodel.ConnectionOrder
	HostTrustChange     = vaultmodel.HostTrustChange
)

var (
	EffectiveProtocol      = vaultmodel.EffectiveProtocol
	ValidProtocol          = vaultmodel.ValidProtocol
	IsFTPProtocol          = vaultmodel.IsFTPProtocol
	DefaultPortForProtocol = vaultmodel.DefaultPortForProtocol
)
