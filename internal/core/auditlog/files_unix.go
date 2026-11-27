//go:build !windows

package auditlog

import (
	"errors"
	"fmt"
	"os"

	"sshclient/internal/platform/privatefs"

	"golang.org/x/sys/unix"
)

func openPrivate(path string, create bool) (*os.File, error) {
	flags := os.O_RDWR | os.O_APPEND
	if create {
		flags |= os.O_CREATE
	}
	f, err := privatefs.OpenFile(path, flags, privatefs.Options{RejectHardLinks: true})
	for _, violation := range []error{privatefs.ErrNotRegular, privatefs.ErrNotPrivate, privatefs.ErrWrongOwner, privatefs.ErrHardLink} {
		if errors.Is(err, violation) {
			return nil, errors.New("历史文件必须为当前用户私有的普通文件（权限0600）")
		}
	}
	return f, err
}

func fileIdentity(f *os.File) (string, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), nil
}
