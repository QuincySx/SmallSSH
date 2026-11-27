//go:build linux || windows

package broker

import "sshclient/internal/identityagent"

func (s *Server) startPackagedIdentityAgent() {
	if identityagent.HasUSBIdentities(s.dir) {
		_, _ = s.identityController()
	}
}
