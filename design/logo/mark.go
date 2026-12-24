// Package logo embeds SmallSSH's standalone shield without the app icon tile.
package logo

import _ "embed"

// MarkInk is the original single-color shield on a transparent background.
//
//go:embed mark-ink.svg
var MarkInk []byte
