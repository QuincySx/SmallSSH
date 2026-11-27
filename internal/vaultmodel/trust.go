package vaultmodel

// HostTrustChange pins only the host key observed after an explicit connect.
// It cannot replace credentials, routing, or newer edits from another window.
type HostTrustChange struct {
	ID          string `json:"id"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Previous    string `json:"previous"`
	Fingerprint string `json:"fingerprint"`
	// Algorithm is the key type of Fingerprint as the probe observed it. A frontend
	// that predates the field leaves it empty, which clears the stored value.
	Algorithm string `json:"algorithm,omitempty"`
}
