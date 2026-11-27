package auditlog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// forgedChain returns n records that link to each other, the first naming prev.
func forgedChain(t *testing.T, prev string, n int) []byte {
	t.Helper()
	var out bytes.Buffer
	for i := 0; i < n; i++ {
		v := event(100 + i)
		v.Event = "forged"
		v.Prev = prev
		line, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(line)
		prev = hex.EncodeToString(digest[:])
		out.Write(line)
		out.WriteByte('\n')
	}
	return out.Bytes()
}

func rotatedHistory(t *testing.T) (string, int) {
	t.Helper()
	s, path := openTest(t)
	s.maxBytes = 600
	for i := 0; i < 16; i++ {
		appendEvent(t, s, i)
	}
	n, err := s.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	archives, _ := filepath.Glob(path + ".archive-*")
	if len(archives) == 0 {
		t.Fatal("fixture did not archive a segment")
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatal("fixture did not keep a previous segment", err)
	}
	return path, n
}

// A rewritten segment that starts with an unlinked record must not restart the
// chain after archived history, even when the rest of the segment is consistent.
func TestRewrittenSegmentCannotRestartChainAfterArchive(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rewrite func(t *testing.T, path string)
	}{
		{"current segment", func(t *testing.T, path string) {
			if err := os.WriteFile(path, forgedChain(t, "", 3), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"previous and current segments", func(t *testing.T, path string) {
			forged := forgedChain(t, "", 4)
			lines := bytes.SplitAfter(forged, []byte{'\n'})
			if err := os.WriteFile(path+".1", bytes.Join(lines[:2], nil), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, bytes.Join(lines[2:], nil), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, _ := rotatedHistory(t)
			tc.rewrite(t, path)
			if s, err := Open(path); !errors.Is(err, ErrTampered) {
				if s != nil {
					s.Close()
				}
				t.Fatalf("Open accepted a restarted chain: %v", err)
			}
			unseeded := &Store{path: path, maxBytes: MaxFileBytes}
			if _, err := unseeded.Verify(); !errors.Is(err, ErrTampered) {
				t.Fatalf("Verify accepted a restarted chain: %v", err)
			}
		})
	}
}

// The first record of a later segment must name the last record of the segment
// before it; a link to anything else is refused.
func TestLaterSegmentMustNameArchivedPredecessor(t *testing.T) {
	path, _ := rotatedHistory(t)
	if err := os.WriteFile(path, forgedChain(t, hex.EncodeToString(make([]byte, sha256.Size)), 3), 0o600); err != nil {
		t.Fatal(err)
	}
	unseeded := &Store{path: path, maxBytes: MaxFileBytes}
	if _, err := unseeded.Verify(); !errors.Is(err, ErrTampered) {
		t.Fatalf("Verify accepted a segment linked to an unknown record: %v", err)
	}
}

// Pre-chain records at the start of the oldest history still open, and rotation
// carries the chain on from them.
func TestLegacyOldestSegmentStillVerifiesAcrossRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	legacy := `{"time":"2026-10-01T00:00:00Z","event":"requested","kind":"exec"}
{"time":"2026-10-01T00:00:01Z","event":"ended","kind":"exec"}
`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.maxBytes = 600
	for i := 0; i < 12; i++ {
		appendEvent(t, s, i)
	}
	if n, err := s.Verify(); err != nil || n != 14 {
		t.Fatalf("Verify = %d, %v; want 14", n, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(path); err != nil {
		t.Fatalf("legacy history refused after rotation: %v", err)
	}
	s.Close()
}

// A crash between linking the previous segment into the archive and unlinking
// it leaves two names for one inode. Reopening must finish that step instead of
// refusing the hard link forever.
func TestInterruptedArchiveLinkIsRecoveredOnOpen(t *testing.T) {
	path, records := rotatedHistory(t)
	archives, _ := filepath.Glob(path + ".archive-*")
	sort.Strings(archives)
	var newest uint64
	if _, err := fmt.Sscanf(filepath.Base(archives[len(archives)-1]), "audit.jsonl.archive-%d", &newest); err != nil {
		t.Fatal(err)
	}
	residue := fmt.Sprintf("%s.archive-%020d", path, newest+1)
	if err := os.Link(path+".1", residue); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatalf("interrupted archive locked the history: %v", err)
	}
	defer s.Close()
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatal("duplicate previous segment was kept", err)
	}
	if _, err := os.Stat(residue); err != nil {
		t.Fatal("archived segment was lost", err)
	}
	if n, err := s.Verify(); err != nil || n != records {
		t.Fatalf("Verify after recovery = %d, %v; want %d", n, err, records)
	}
	s.maxBytes = 600
	for i := 100; i < 116; i++ {
		appendEvent(t, s, i)
	}
	if n, err := s.Verify(); err != nil || n != records+16 {
		t.Fatalf("Verify after rotating again = %d, %v; want %d", n, err, records+16)
	}
	after, _ := filepath.Glob(path + ".archive-*")
	if len(after) <= len(archives)+1 {
		t.Fatal("rotation did not continue after recovery", len(archives), len(after))
	}
}

// Recovery only removes a previous segment that is the newest archive itself.
func TestDistinctPreviousSegmentIsNotTreatedAsArchiveResidue(t *testing.T) {
	path, _ := rotatedHistory(t)
	s := &Store{path: path, maxBytes: MaxFileBytes}
	if err := s.recoverInterruptedArchive(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatal("recovery removed an independent previous segment", err)
	}
}
