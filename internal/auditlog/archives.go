package auditlog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Segments are retained until the owner removes the whole workbench. Rotation
// bounds individual files, never the amount of history available for audit.
func (s *Store) paths() ([]string, error) {
	entries, err := os.ReadDir(filepath.Dir(s.path))
	if err != nil {
		return nil, err
	}
	prefix := filepath.Base(s.path) + ".archive-"
	var archives []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		n := strings.TrimPrefix(e.Name(), prefix)
		if len(n) != 20 {
			return nil, errors.New("审计归档文件名无效")
		}
		if _, err := strconv.ParseUint(n, 10, 64); err != nil {
			return nil, errors.New("审计归档文件名无效")
		}
		archives = append(archives, filepath.Join(filepath.Dir(s.path), e.Name()))
	}
	sort.Strings(archives)
	return append(archives, s.path+".1", s.path), nil
}

// recoverInterruptedArchive finishes a rotation that stopped between linking
// the previous segment into the archive and unlinking it. Both names then refer
// to one inode, which the private file checks refuse as a hard link. Only the
// newest archive can be that link, and dropping the duplicate name loses nothing.
func (s *Store) recoverInterruptedArchive() error {
	previous, err := os.Lstat(s.path + ".1")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	paths, err := s.paths()
	if err != nil {
		return err
	}
	if len(paths) <= 2 {
		return nil
	}
	newest, err := os.Lstat(paths[len(paths)-3])
	if err != nil {
		return err
	}
	if !previous.Mode().IsRegular() || !newest.Mode().IsRegular() || !os.SameFile(previous, newest) {
		return nil
	}
	return os.Remove(s.path + ".1")
}

func (s *Store) retainArchive() error {
	f, err := openPrivate(s.path+".1", false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	paths, err := s.paths()
	if err != nil {
		return err
	}
	var next uint64 = 1
	if len(paths) > 2 {
		last := paths[len(paths)-3]
		n, err := strconv.ParseUint(strings.TrimPrefix(last, s.path+".archive-"), 10, 64)
		if err != nil || n == ^uint64(0) {
			return errors.New("审计归档编号无效")
		}
		next = n + 1
	}
	destination := fmt.Sprintf("%s.archive-%020d", s.path, next)
	// Link is exclusive: an unexpected file can never be replaced. The broker
	// owns the directory lock. A crash between link and unlink is finished by
	// recoverInterruptedArchive on the next Open.
	if err := os.Link(s.path+".1", destination); err != nil {
		return err
	}
	if err := os.Remove(s.path + ".1"); err != nil {
		_ = os.Remove(destination)
		return err
	}
	return nil
}
