package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"io"
	"time"

	"sshclient/internal/model/snippet"
)

const BackupFormat = "smallssh-backup"
const BackupVersion = 1

var ErrBackupInvalid = errors.New("备份文件无效、密码不正确或文件已损坏")

// BackupHeader is authenticated as AES-GCM AAD.
type BackupHeader struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	Salt    []byte `json:"salt"`
	ID      []byte `json:"id"`
}

type backupEnvelope struct {
	Header     BackupHeader `json:"header"`
	Nonce      []byte       `json:"nonce"`
	Ciphertext []byte       `json:"ciphertext"`
}

// BackupData holds portable vault data only: saved connections, routes,
// snippets, and server notes. It never includes active sessions, grants,
// device auth state, or local audit chain checkpoints.
type BackupData struct {
	Version   int                   `json:"version"`
	CreatedAt time.Time             `json:"createdAt"`
	Routes    []SavedRoute          `json:"routes,omitempty"`
	Profiles  []Profile             `json:"profiles"`
	Snippets  []snippet.Command     `json:"snippets,omitempty"`
	Notes     map[string]ServerNote `json:"serverNotes,omitempty"`
}

// BackupRestoreStep is one profile or route save operation ordered by dependency.
type BackupRestoreStep struct {
	Profile *Profile
	Route   *SavedRoute
}

// BackupRestorePlan summarizes what restoring a backup will add or update.
type BackupRestorePlan struct {
	NewProfiles      int
	ConflictProfiles int
	NewRoutes        int
	ConflictRoutes   int
	NewSnippets      int
	ConflictSnippets int
	NotesCount       int

	Profiles []Profile
	Routes   []SavedRoute
	Steps    []BackupRestoreStep
	Snippets []snippet.Command
	Notes    map[string]ServerNote
}

// ExportBackup opens vaultFile with masterPass and seals its portable contents
// into an independent password-encrypted backup file.
func ExportBackup(vaultFile string, masterPass, backupPass []byte) ([]byte, error) {
	if len(backupPass) < 12 {
		return nil, errors.New("备份密码至少 12 字节，请使用较长的独立口令")
	}
	sess, err := Read(vaultFile, masterPass)
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	return sess.ExportBackupData(backupPass)
}

// ExportBackupData seals a live unlocked Session's portable data with backupPass.
func (s *Session) ExportBackupData(backupPass []byte) ([]byte, error) {
	if len(backupPass) < 12 {
		return nil, errors.New("备份密码至少 12 字节，请使用较长的独立口令")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrUnlock
	}
	data := BackupData{
		Version:   BackupVersion,
		CreatedAt: time.Now().UTC(),
		Routes:    make([]SavedRoute, 0, len(s.routes)),
		Profiles:  make([]Profile, 0, len(s.profiles)),
		Snippets:  make([]snippet.Command, 0, len(s.snippets)),
		Notes:     cloneNotes(s.notes),
	}
	for _, r := range s.routes {
		data.Routes = append(data.Routes, r)
	}
	for _, p := range s.profiles {
		data.Profiles = append(data.Profiles, cloneProfile(p))
	}
	for _, cmd := range s.snippets {
		c := cmd.Clone()
		c.History = nil
		data.Snippets = append(data.Snippets, c)
	}
	s.mu.Unlock()

	plain, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	defer wipe(plain)

	header := BackupHeader{
		Format:  BackupFormat,
		Version: BackupVersion,
		Salt:    random(16),
		ID:      random(16),
	}
	key := derive(backupPass, header.Salt)
	defer wipe(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := random(aead.NonceSize())
	aad, err := json.Marshal(header)
	if err != nil {
		return nil, err
	}
	env := backupEnvelope{
		Header:     header,
		Nonce:      nonce,
		Ciphertext: aead.Seal(nil, nonce, plain, aad),
	}
	return json.Marshal(env)
}

// OpenBackup decrypts and validates an encrypted backup blob using backupPass.
func OpenBackup(raw, backupPass []byte) (BackupData, error) {
	if len(raw) > maxFileSize {
		return BackupData{}, ErrBackupInvalid
	}
	var env backupEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&env) != nil || dec.Decode(&struct{}{}) != io.EOF {
		return BackupData{}, ErrBackupInvalid
	}
	if env.Header.Format != BackupFormat || env.Header.Version != BackupVersion || len(env.Header.Salt) != 16 || len(env.Header.ID) != 16 || len(env.Nonce) != 12 || len(env.Ciphertext) < 16 {
		return BackupData{}, ErrBackupInvalid
	}
	key := derive(backupPass, env.Header.Salt)
	defer wipe(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return BackupData{}, ErrBackupInvalid
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return BackupData{}, ErrBackupInvalid
	}
	aad, err := json.Marshal(env.Header)
	if err != nil {
		return BackupData{}, ErrBackupInvalid
	}
	plain, err := aead.Open(nil, env.Nonce, env.Ciphertext, aad)
	if err != nil {
		wipe(plain)
		return BackupData{}, ErrBackupInvalid
	}
	defer wipe(plain)

	var data BackupData
	if err := json.Unmarshal(plain, &data); err != nil || data.Version != BackupVersion {
		return BackupData{}, ErrBackupInvalid
	}
	for _, p := range data.Profiles {
		if err := ValidateStored(p); err != nil {
			return BackupData{}, err
		}
	}
	for _, r := range data.Routes {
		if err := r.Validate(); err != nil {
			return BackupData{}, err
		}
	}
	if err := validateRouteChanges(data.Profiles, data.Routes, nil, nil); err != nil {
		return BackupData{}, err
	}
	for _, cmd := range data.Snippets {
		if err := snippet.Validate(cmd); err != nil {
			return BackupData{}, err
		}
	}
	for _, note := range data.Notes {
		if len(note.Manual) > 64<<10 {
			return BackupData{}, errors.New("备份中的服务器备注过长")
		}
	}
	return data, nil
}

// topoSortRestoreSteps jointly orders profiles and saved routes so every
// dependency (Profile.Network.Relay -> Profile, Profile.Network.RouteID -> SavedRoute,
// SavedRoute.Relay -> Profile) is saved before any item referencing it.
func topoSortRestoreSteps(profiles []Profile, routes []SavedRoute) ([]Profile, []SavedRoute, []BackupRestoreStep) {
	profByID := make(map[string]Profile, len(profiles))
	for _, p := range profiles {
		profByID[p.ID] = p
	}
	routeByID := make(map[string]SavedRoute, len(routes))
	for _, r := range routes {
		routeByID[r.ID] = r
	}
	visitedProf := make(map[string]int, len(profiles))
	visitedRoute := make(map[string]int, len(routes))
	orderedProfs := make([]Profile, 0, len(profiles))
	orderedRoutes := make([]SavedRoute, 0, len(routes))
	steps := make([]BackupRestoreStep, 0, len(profiles)+len(routes))

	var visitProf func(id string)
	var visitRoute func(id string)

	visitRoute = func(id string) {
		if visitedRoute[id] != 0 {
			return
		}
		r, ok := routeByID[id]
		if !ok {
			return
		}
		visitedRoute[id] = 1
		if r.Relay != "" {
			visitProf(r.Relay)
		}
		visitedRoute[id] = 2
		rCopy := r
		orderedRoutes = append(orderedRoutes, rCopy)
		steps = append(steps, BackupRestoreStep{Route: &rCopy})
	}

	visitProf = func(id string) {
		if visitedProf[id] != 0 {
			return
		}
		p, ok := profByID[id]
		if !ok {
			return
		}
		visitedProf[id] = 1
		if p.Network.Relay != "" && p.Network.Relay != p.ID {
			visitProf(p.Network.Relay)
		}
		if p.Network.RouteID != "" {
			visitRoute(p.Network.RouteID)
		}
		visitedProf[id] = 2
		pCopy := cloneProfile(p)
		orderedProfs = append(orderedProfs, pCopy)
		steps = append(steps, BackupRestoreStep{Profile: &pCopy})
	}

	for _, r := range routes {
		visitRoute(r.ID)
	}
	for _, p := range profiles {
		visitProf(p.ID)
	}
	return orderedProfs, orderedRoutes, steps
}

// PlanBackupRestore computes a merge/overwrite plan against the current vault.
// Profiles are topologically sorted so multi-hop relay references resolve cleanly.
func PlanBackupRestore(data BackupData, existingProfiles []Summary, existingRoutes []RouteSummary, existingSnippets []snippet.Command, overwrite bool) BackupRestorePlan {
	plan := BackupRestorePlan{Notes: map[string]ServerNote{}}
	existingProfileIDs := map[string]bool{}
	for _, s := range existingProfiles {
		existingProfileIDs[s.ID] = true
	}
	existingRouteIDs := map[string]bool{}
	for _, r := range existingRoutes {
		existingRouteIDs[r.ID] = true
	}
	existingSnippetIDs := map[string]bool{}
	for _, c := range existingSnippets {
		existingSnippetIDs[c.ID] = true
	}

	var chosenProfiles []Profile
	willExistProfiles := map[string]bool{}
	for id := range existingProfileIDs {
		willExistProfiles[id] = true
	}
	for _, p := range data.Profiles {
		conflict := existingProfileIDs[p.ID]
		if conflict {
			plan.ConflictProfiles++
			if !overwrite {
				continue
			}
		} else {
			plan.NewProfiles++
		}
		willExistProfiles[p.ID] = true
		chosenProfiles = append(chosenProfiles, cloneProfile(p))
	}
	var chosenRoutes []SavedRoute
	for _, r := range data.Routes {
		conflict := existingRouteIDs[r.ID]
		if conflict {
			plan.ConflictRoutes++
			if !overwrite {
				continue
			}
		} else {
			plan.NewRoutes++
		}
		chosenRoutes = append(chosenRoutes, r)
	}
	plan.Profiles, plan.Routes, plan.Steps = topoSortRestoreSteps(chosenProfiles, chosenRoutes)

	for _, cmd := range data.Snippets {
		conflict := existingSnippetIDs[cmd.ID]
		if conflict {
			plan.ConflictSnippets++
			if !overwrite {
				continue
			}
		} else {
			plan.NewSnippets++
		}
		c := cmd.Clone()
		c.History = nil
		plan.Snippets = append(plan.Snippets, c)
	}

	for hostID, note := range data.Notes {
		if !willExistProfiles[hostID] {
			continue
		}
		if existingProfileIDs[hostID] && !overwrite {
			continue
		}
		plan.Notes[hostID] = note
		plan.NotesCount++
	}
	return plan
}
