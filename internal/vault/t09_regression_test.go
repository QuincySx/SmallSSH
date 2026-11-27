package vault

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestOpenRejectsMalformedEnvelopeBeforeKeyDerivation(t *testing.T) {
	s, err := New(testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	valid, err := s.Seal()
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	original := derive
	derive = func(pass, salt []byte) []byte {
		calls.Add(1)
		return original(pass, salt)
	}
	defer func() { derive = original }()

	mutate := func(edit func(map[string]any, map[string]any)) []byte {
		var top map[string]any
		if err := json.Unmarshal(valid, &top); err != nil {
			t.Fatal(err)
		}
		edit(top, top["header"].(map[string]any))
		data, err := json.Marshal(top)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	cases := map[string][]byte{
		"unknown top-level field": mutate(func(top, _ map[string]any) { top["kdf"] = "weak" }),
		"unknown header field":    mutate(func(_, header map[string]any) { header["iterations"] = 1 }),
		"version":                 mutate(func(_, header map[string]any) { header["version"] = Version + 1 }),
		"short salt":              mutate(func(_, header map[string]any) { header["salt"] = []byte("short") }),
		"missing id":              mutate(func(_, header map[string]any) { delete(header, "id") }),
		"short nonce":             mutate(func(top, _ map[string]any) { top["nonce"] = make([]byte, 11) }),
		"short ciphertext":        mutate(func(top, _ map[string]any) { top["ciphertext"] = make([]byte, 15) }),
		"trailing value":          append(append([]byte(nil), valid...), []byte(` {}`)...),
		"not json":                []byte(`{"header":`),
	}
	for name, data := range cases {
		session, err := Open(data, testPass)
		if session != nil {
			session.Close()
		}
		if err != ErrUnlock {
			t.Errorf("%s: Open error = %v, want ErrUnlock", name, err)
		}
		if session, err = OpenKey(data, make([]byte, 32)); session != nil || err != ErrUnlock {
			t.Errorf("%s: OpenKey = %v, %v; want ErrUnlock", name, session, err)
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("malformed envelopes ran Argon2id %d times", got)
	}
	opened, err := Open(append(append([]byte(nil), valid...), '\n'), testPass)
	if err != nil {
		t.Fatalf("Open valid envelope with trailing newline: %v", err)
	}
	opened.Close()
	if got := calls.Load(); got != 1 {
		t.Fatalf("valid envelope ran Argon2id %d times, want 1", got)
	}
}

// Each writer below changes a different part of one profile. A read-modify-write
// that drops the lock between its read and its write would reapply a stale copy
// of the other writer's field.
func TestConcurrentProfileWritesKeepEveryUpdate(t *testing.T) {
	s, err := New(testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	file := filepath.Join(t.TempDir(), "vault.json")
	if err = Save(file, s, true); err != nil {
		t.Fatal(err)
	}
	base := profile()
	if err = s.SaveProfile(file, base); err != nil {
		t.Fatal(err)
	}
	const rounds = 40
	vnc := func(i int) VNCSettings {
		return VNCSettings{Address: "127.0.0.1:5900", Mode: "direct", Password: fmt.Sprintf("synthetic-vnc-%d", i)}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 3*rounds)
	wg.Go(func() {
		for i := range rounds {
			details := s.Summaries()[0]
			details.Name = fmt.Sprintf("details-%d", i)
			if err := s.SaveDetails(file, details); err != nil {
				errs <- err
			}
		}
	})
	wg.Go(func() {
		for i := range rounds {
			if err := s.SaveVNCSettings(file, base.ID, vnc(i)); err != nil {
				errs <- err
			}
		}
	})
	wg.Go(func() {
		for i := range rounds {
			change := base
			change.Password = ""
			change.Group = fmt.Sprintf("group-%d", i)
			if _, err := s.SaveChange(file, ProfileChange{Profile: change, KeepCredential: true}, nil); err != nil {
				errs <- err
			}
			if _, err := s.ResolveChange(ProfileChange{Profile: change, KeepCredential: true}); err != nil {
				errs <- err
			}
		}
	})
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	check := func(source string, got Profile) {
		t.Helper()
		if got.VNC != vnc(rounds-1) {
			t.Fatalf("%s lost the last VNC update: %+v", source, got.VNC)
		}
		if got.Password != base.Password {
			t.Fatalf("%s lost the kept credential", source)
		}
	}
	got, err := s.Profile(base.ID)
	if err != nil {
		t.Fatal(err)
	}
	check("memory", got)
	reopened, err := Read(file, testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	persisted, err := reopened.Profile(base.ID)
	if err != nil {
		t.Fatal(err)
	}
	check("disk", persisted)
	memory, _ := json.Marshal(got)
	disk, _ := json.Marshal(persisted)
	if !bytes.Equal(memory, disk) {
		t.Fatalf("memory and disk diverged:\n%s\n%s", memory, disk)
	}
}

func TestSaveChangeChecksBeforeWriting(t *testing.T) {
	s, err := New(testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	file := filepath.Join(t.TempDir(), "vault.json")
	base := profile()
	if err = s.SaveProfile(file, base); err != nil {
		t.Fatal(err)
	}
	change := base
	change.Name = "rejected rename"
	rejected := fmt.Errorf("synthetic check failure")
	if _, err = s.SaveChange(file, ProfileChange{Profile: change, KeepCredential: true}, func(p Profile) error {
		if p.Password != base.Password {
			t.Errorf("check saw an unresolved credential")
		}
		return rejected
	}); err != rejected {
		t.Fatalf("SaveChange error = %v, want the check error", err)
	}
	if got, _ := s.Profile(base.ID); got.Name != base.Name {
		t.Fatalf("rejected change was applied: %q", got.Name)
	}
}
