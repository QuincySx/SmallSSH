// Package privatefs creates, opens and replaces files that only the current
// user may access. Frontends reach it through vault and localipc, so it depends
// on the standard library and golang.org/x/sys alone.
//
// On Unix a private file is a regular file owned by the current user with no
// group or other permission bits, opened without following a final symbolic
// link. On Windows it is a regular file (never a reparse point) owned by the
// current user; files this package creates or opens for writing carry a
// protected DACL that grants only that user access.
package privatefs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

var (
	// ErrDurability means the new file is visible but directory sync failed.
	ErrDurability = errors.New("文件已写入，目录同步失败，持久化未确认")
	ErrNotRegular = errors.New("privatefs: not a regular file")
	ErrNotDir     = errors.New("privatefs: not a directory")
	ErrNotPrivate = errors.New("privatefs: accessible to other users")
	ErrWrongOwner = errors.New("privatefs: not owned by the current user")
	ErrHardLink   = errors.New("privatefs: file has more than one hard link")
	ErrTooLarge   = errors.New("privatefs: file exceeds the size limit")
	errTruncate   = errors.New("privatefs: O_TRUNC is not supported; use WriteFileAtomic")
)

// Options adds checks that only some callers need.
type Options struct {
	// RejectHardLinks refuses a file that another directory entry also names.
	RejectHardLinks bool
}

func pathError(op, path string, err error) error {
	return &os.PathError{Op: op, Path: path, Err: err}
}

// ReadFile reads a private file of at most limit bytes.
func ReadFile(path string, limit int64) ([]byte, error) {
	f, err := OpenFile(path, os.O_RDONLY, Options{})
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() > limit {
		return nil, pathError("read", path, ErrTooLarge)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		clear(data)
		return nil, err
	}
	if int64(len(data)) > limit {
		clear(data)
		return nil, pathError("read", path, ErrTooLarge)
	}
	return data, nil
}

// WriteFileAtomic replaces path with data through a private temporary file in
// the same directory, synced before the rename. A crash leaves either the old
// or the new content, never a partial file. An existing link at path is
// replaced, not followed.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := createTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	name := f.Name()
	committed := false
	defer func() {
		if !committed {
			os.Remove(name)
		}
	}()
	if err = writeSyncClose(f, data); err != nil {
		return err
	}
	if err = replace(name, path); err != nil {
		return err
	}
	committed = true
	return confirmDirectory(dir)
}

// WriteFileExclusive creates path with data and fails if anything already
// exists there.
func WriteFileExclusive(path string, data []byte) error {
	f, err := OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, Options{})
	if err != nil {
		return err
	}
	if err = writeSyncClose(f, data); err != nil {
		os.Remove(path)
		return err
	}
	return confirmDirectory(filepath.Dir(path))
}

func confirmDirectory(dir string) error {
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("%w: %w", ErrDurability, err)
	}
	return nil
}

func writeSyncClose(f *os.File, data []byte) error {
	_, err := f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func createTemp(dir, prefix string) (*os.File, error) {
	var suffix [8]byte
	for range 100 {
		if _, err := rand.Read(suffix[:]); err != nil {
			return nil, err
		}
		name := filepath.Join(dir, prefix+hex.EncodeToString(suffix[:]))
		f, err := OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, Options{})
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// A restrictive umask may have dropped the owner's write bit.
		if err = f.Chmod(0o600); err != nil {
			f.Close()
			os.Remove(name)
			return nil, err
		}
		return f, nil
	}
	return nil, pathError("createtemp", filepath.Join(dir, prefix+"*"), fs.ErrExist)
}
