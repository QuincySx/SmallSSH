package auditlog

import (
	"errors"
	"fmt"
	"os"

	"sshclient/internal/platform/privatefs"

	"golang.org/x/sys/windows"
)

// openPrivate opens the reparse point itself and allows renaming the verified
// handle during rotation. A created file carries the private DACL from the
// start; an existing one has it applied to the handle, never a raced path.
func openPrivate(path string, create bool) (*os.File, error) {
	flags := os.O_RDWR | os.O_APPEND
	if create {
		flags |= os.O_CREATE
	}
	f, err := privatefs.OpenFile(path, flags, privatefs.Options{RejectHardLinks: true})
	switch {
	case errors.Is(err, privatefs.ErrNotRegular):
		return nil, errors.New("历史文件必须是普通文件")
	case errors.Is(err, privatefs.ErrHardLink):
		return nil, errors.New("历史文件不能是链接")
	case errors.Is(err, privatefs.ErrWrongOwner):
		return nil, errors.New("历史文件不属于当前用户")
	}
	return f, err
}

func fileIdentity(f *os.File) (string, error) {
	var st windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &st); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d:%d", st.VolumeSerialNumber, st.FileIndexHigh, st.FileIndexLow), nil
}
