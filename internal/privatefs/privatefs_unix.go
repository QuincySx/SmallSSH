//go:build !windows

package privatefs

import (
	"os"

	"golang.org/x/sys/unix"
)

// OpenFile opens path with os.O_* flags, never following a final symbolic link,
// and verifies the opened descriptor rather than the path. O_NONBLOCK keeps a
// planted FIFO from blocking the open; it is cleared once the file is known to
// be regular.
func OpenFile(path string, flag int, opts Options) (*os.File, error) {
	if flag&os.O_TRUNC != 0 {
		return nil, pathError("open", path, errTruncate)
	}
	fd, err := open(path, flag|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		if err == unix.ELOOP || err == unix.EISDIR {
			err = ErrNotRegular
		}
		return nil, pathError("open", path, err)
	}
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err == nil {
		err = checkFile(&st, opts)
	}
	if err == nil {
		err = unix.SetNonblock(fd, false)
	}
	if err != nil {
		unix.Close(fd)
		return nil, pathError("open", path, err)
	}
	return os.NewFile(uintptr(fd), path), nil
}

func checkFile(st *unix.Stat_t, opts Options) error {
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		return ErrNotRegular
	case st.Uid != uint32(os.Getuid()):
		return ErrWrongOwner
	case st.Mode&0o077 != 0:
		return ErrNotPrivate
	case opts.RejectHardLinks && st.Nlink != 1:
		return ErrHardLink
	}
	return nil
}

// MkdirAll creates missing directories with mode 0700. It does not verify an
// existing directory; EnsureDir does.
func MkdirAll(dir string) error { return os.MkdirAll(dir, 0o700) }

// EnsureDir creates dir if needed and verifies, through an opened descriptor,
// that it is a real directory owned by the current user with mode 0700 or
// narrower.
func EnsureDir(dir string) error {
	if err := MkdirAll(dir); err != nil {
		return err
	}
	fd, err := open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		if err == unix.ELOOP || err == unix.ENOTDIR {
			err = ErrNotDir
		}
		return pathError("open", dir, err)
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil {
		return pathError("fstat", dir, err)
	}
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFDIR:
		err = ErrNotDir
	case st.Uid != uint32(os.Getuid()):
		err = ErrWrongOwner
	case st.Mode&0o077 != 0:
		err = ErrNotPrivate
	}
	if err != nil {
		return pathError("open", dir, err)
	}
	return nil
}

func open(path string, flag int, perm uint32) (int, error) {
	for {
		fd, err := unix.Open(path, flag|unix.O_CLOEXEC, perm)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

func replace(from, to string) error { return os.Rename(from, to) }

// syncDir makes a completed rename durable. File systems that cannot sync a
// directory report EINVAL or ENOTSUP; the rename itself has still happened.
func syncDir(dir string) error {
	fd, err := open(dir, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return pathError("open", dir, err)
	}
	defer unix.Close(fd)
	for {
		err = unix.Fsync(fd)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil && err != unix.EINVAL && err != unix.ENOTSUP {
		return pathError("fsync", dir, err)
	}
	return nil
}
