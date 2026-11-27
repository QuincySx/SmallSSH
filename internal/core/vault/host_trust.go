package vault

import (
	"encoding/base64"
	"errors"
	"strings"
)

func (s *Session) SaveHostTrust(file string, change HostTrustChange) error {
	decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(change.Fingerprint, "SHA256:"))
	if !strings.HasPrefix(change.Fingerprint, "SHA256:") || err != nil || len(decoded) != 32 || base64.RawStdEncoding.EncodeToString(decoded) != strings.TrimPrefix(change.Fingerprint, "SHA256:") {
		return errors.New("服务器指纹格式无效")
	}

	if !validHostKeyAlgorithm(change.Algorithm) {
		return errors.New("服务器密钥类型无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrUnlock
	}
	for i, p := range s.profiles {
		if p.ID != change.ID {
			continue
		}
		if p.Host != change.Host || p.Port != change.Port || p.Fingerprint != change.Previous {
			return errors.New("连接目标或指纹已更新，请重新连接")
		}
		next := append([]Profile(nil), s.profiles...)
		next[i].Fingerprint = change.Fingerprint
		next[i].HostKeyAlgorithm = change.Algorithm
		copy := &Session{header: s.header, key: s.key, profiles: next, routes: s.routes, snippets: s.snippets, notes: s.notes, auditHead: s.auditHead}
		if err := Save(file, copy, false); err != nil {
			return err
		}
		s.profiles = next
		return nil
	}
	return errors.New("连接不存在")
}

// validHostKeyAlgorithm accepts an empty value or an SSH algorithm name. The
// name is only ever used to order a handshake, but it comes from the wire.
func validHostKeyAlgorithm(name string) bool {
	if len(name) > 64 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '@') {
			return false
		}
	}
	return true
}
