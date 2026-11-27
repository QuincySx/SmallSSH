package vault

import (
	"errors"
)

func (s *Session) VNCSettings(id string) (VNCSettings, error) {
	p, err := s.Profile(id)
	return p.VNC, err
}

func (s *Session) SaveVNCSettings(file, id string, settings VNCSettings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrUnlock
	}
	profiles := append([]Profile(nil), s.profiles...)
	found := false
	for i := range profiles {
		if profiles[i].ID == id {
			profiles[i].VNC, found = settings, true
			break
		}
	}
	if !found {
		return errors.New("连接不存在")
	}
	copy := &Session{header: s.header, key: s.key, routes: s.routes, profiles: profiles, snippets: s.snippets, notes: s.notes, auditHead: s.auditHead}
	if err := Save(file, copy, false); err != nil {
		return err
	}
	s.profiles = profiles
	return nil
}
