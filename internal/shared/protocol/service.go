package protocol

import (
	"sshclient/internal/core/approval"
	"time"
)

const (
	ServiceProtocolMajor       = 1
	ServiceProtocolMinor       = 5 // 5: preserve a single exec request across unlock
	ServiceLockedCommandMinor  = 5
	ServiceInitialGrantMinor   = 4
	ServiceUnlockNoticeMinor   = 3
	ServiceActionRequestUnlock = "requestUnlock"
	ServiceStateLocked         = "locked"
	ServiceStateUnlocked       = "unlocked"
	ServiceStateStopping       = "stopping"
)

// LockedGrant is held only for the lifetime of the waiting local connection.
type LockedGrant struct {
	Command string              `json:"command,omitempty"`
	Host    string              `json:"host"`
	Client  string              `json:"client"`
	Scope   approval.GrantScope `json:"scope"`
	Peer    approval.Peer       `json:"peer,omitzero"`
	ID      string              `json:"id,omitempty"`
	Expires time.Time           `json:"expires,omitzero"`
}

type ServiceMessage struct {
	LockedGrant  *LockedGrant      `json:"lockedGrant,omitempty"`
	Action       string            `json:"action"`
	Major        int               `json:"major"`
	Minor        int               `json:"minor"`
	Epoch        string            `json:"epoch"`
	Status       *ServiceStatus    `json:"status,omitempty"`
	ErrorCode    string            `json:"errorCode,omitempty"`
	Error        string            `json:"error,omitempty"`
	Challenge    string            `json:"challenge,omitempty"`
	Generation   uint64            `json:"generation,omitempty"`
	ID           string            `json:"id,omitempty"`
	OwnerPrepare *OwnerPrepare     `json:"ownerPrepare,omitempty"`
	UnlockKey    []byte            `json:"unlockKey,omitempty"`
	Proof        []byte            `json:"proof,omitempty"`
	OwnerInfo    *ServiceOwnerInfo `json:"ownerInfo,omitempty"`
	// QuickUnlock is an opaque system-verification envelope. It is secret
	// material: callers clear it after use, like UnlockKey.
	QuickUnlock      []byte            `json:"quickUnlock,omitempty"`
	QuickUnlockState *QuickUnlockState `json:"quickUnlockState,omitempty"`
}

// QuickUnlockState says whether the service holds an envelope this caller may
// use. It never carries the envelope itself.
type QuickUnlockState struct {
	Available bool      `json:"available"`
	Expires   time.Time `json:"expires,omitempty"`
}

type ServiceStatus struct {
	State             string     `json:"state"`
	StartedAt         time.Time  `json:"startedAt"`
	ProtocolMajor     int        `json:"protocolMajor"`
	ProtocolMinor     int        `json:"protocolMinor"`
	Generation        uint64     `json:"generation"`
	UnlockNoticeUntil *time.Time `json:"unlockNoticeUntil,omitempty"`
}
