package sshconn

import (
	"slices"

	"golang.org/x/crypto/ssh"
)

// preferHostKeyAlgorithm orders the handshake so a server that holds several
// host keys offers the type the owner confirmed, instead of whichever its
// preference list reaches first. It reorders and never narrows: a server that
// rotated to another key type still completes the handshake and is then
// refused by the fingerprint check, which is the failure the owner can act on.
// The probe that recorded the fingerprint uses the library default, which
// still accepts SHA-1 "ssh-rsa"; that stays acceptable here, last, so a server
// the probe could read can also be dialled. An empty or unknown name leaves the
// library's own order.
func preferHostKeyAlgorithm(keyType string) []string {
	var preferred []string
	switch keyType {
	case "":
		return nil
	case ssh.KeyAlgoRSA:
		// The key type "ssh-rsa" is signed with SHA-2 by current servers.
		preferred = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	case ssh.CertAlgoRSAv01:
		preferred = []string{ssh.CertAlgoRSASHA512v01, ssh.CertAlgoRSASHA256v01}
	default:
		preferred = []string{keyType}
	}
	accepted := append(ssh.SupportedAlgorithms().HostKeys, ssh.InsecureAlgorithms().HostKeys...)
	var order []string
	for _, name := range preferred {
		if slices.Contains(accepted, name) {
			order = append(order, name)
		}
	}
	if len(order) == 0 {
		return nil
	}
	for _, name := range accepted {
		if !slices.Contains(order, name) {
			order = append(order, name)
		}
	}
	return order
}
