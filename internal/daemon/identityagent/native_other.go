//go:build windows || linux

package identityagent

import (
	"os"
	"path/filepath"
)

func usbIdentityFile(dir string) string { return filepath.Join(dir, "signing", "usb-identities") }

// HasUSBIdentities reports whether a previously configured endpoint should be published when the vault opens.
func HasUSBIdentities(dir string) bool {
	s, err := os.Stat(usbIdentityFile(dir))
	return err == nil && s.Mode().IsRegular()
}

func newBackend(dir string, proof func([]byte) ([]byte, error)) backend {
	return &usbBackend{file: usbIdentityFile(dir), proof: proof, tools: systemUSBTools, gate: make(chan struct{}, 1)}
}
