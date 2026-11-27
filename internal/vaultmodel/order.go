package vaultmodel

// ConnectionOrder carries public placement metadata only. Its revision detects
// another window changing membership or order while a drag was in progress.
type ConnectionPlacement struct {
	ID    string `json:"id"`
	Group string `json:"group"`
}
type ConnectionOrder struct {
	Revision string                `json:"revision"`
	Items    []ConnectionPlacement `json:"items"`
}
