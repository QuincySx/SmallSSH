package protocol

import (
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vaultmodel"
	"sshclient/internal/model/identitymodel"
	"sshclient/internal/model/snippet"
)

// WorkspaceQuery describes one owner-only read from the workbench. It carries
// no authority by itself; the broker binds it to a one-use owner challenge.
type WorkspaceQuery struct {
	Kind      string `json:"kind,omitempty"`
	HostID    string `json:"hostID,omitempty"`
	CommandID string `json:"commandID,omitempty"`
	Target    string `json:"target,omitempty"`
	System    string `json:"system,omitempty"`
	Parameter int    `json:"parameter,omitempty"`
	After     string `json:"after,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// WorkspaceChange describes one owner-only write to the workbench. It carries
// no authority by itself; the broker binds every field to a one-use owner
// challenge before touching the vault.
type WorkspaceChange struct {
	SetName           string                      `json:"setName,omitempty"`
	HostTrust         *vaultmodel.HostTrustChange `json:"hostTrust,omitempty"`
	GrantPolicy       *approval.GrantPolicyChange `json:"grantPolicy,omitempty"`
	ConnectionOrder   *vaultmodel.ConnectionOrder `json:"connectionOrder,omitempty"`
	Identity          *identitymodel.Change       `json:"identity,omitempty"`
	VNC               *vaultmodel.VNCSettings     `json:"vnc,omitempty"`
	Route             *vaultmodel.SavedRoute      `json:"route,omitempty"`
	KeepRoutePassword bool                        `json:"keepRoutePassword,omitempty"`
	Kind              string                      `json:"kind,omitempty"`
	HostID            string                      `json:"hostID,omitempty"`
	CommandID         string                      `json:"commandID,omitempty"`
	Command           *snippet.Command            `json:"command,omitempty"`
	Note              *vaultmodel.ServerNote      `json:"note,omitempty"`
	Target            string                      `json:"target,omitempty"`
	System            string                      `json:"system,omitempty"`
	Inputs            []string                    `json:"inputs,omitempty"`
	Parameter         int                         `json:"parameter,omitempty"`
}

// WorkspaceResult returns only the data selected by a WorkspaceQuery.
type WorkspaceResult struct {
	ParameterSets []snippet.ParameterSet    `json:"parameterSets,omitempty"`
	Identities    *identitymodel.State      `json:"identities,omitempty"`
	VNC           *vaultmodel.VNCSettings   `json:"vnc,omitempty"`
	Routes        []vaultmodel.RouteSummary `json:"routes,omitempty"`
	Commands      []snippet.Command         `json:"commands,omitempty"`
	Note          *vaultmodel.ServerNote    `json:"note,omitempty"`
	History       []string                  `json:"history,omitempty"`
	Next          string                    `json:"next,omitempty"`
}
