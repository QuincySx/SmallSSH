package vaultmodel

import (
	"time"
)

// Owner-only annotations are deliberately absent from connection summaries
// and the public broker protocol. Both fields share the encrypted vault.
type ServerNote struct {
	Manual     string    `json:"manual,omitempty"`
	Discovered string    `json:"discovered,omitempty"`
	Details    string    `json:"details,omitempty"`
	CheckedAt  time.Time `json:"checkedAt,omitempty"`
	Target     string    `json:"target,omitempty"`
}
