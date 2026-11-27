//go:build windows

package privatefs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OpenFile opens path with os.O_* flags without following a reparse point and
// verifies the opened handle. A file created here gets the private DACL at
// creation, so there is no window with inherited access; an existing file
// opened for writing has the same DACL applied to the verified handle.
//
// O_APPEND does not force appending on Windows; callers seek to the end before
// writing, as the audit log does.
func OpenFile(path string, flag int, opts Options) (*os.File, error) {
	if flag&os.O_TRUNC != 0 {
		return nil, pathError("open", path, errTruncate)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, pathError("open", path, err)
	}
	user, err := currentUser()
	if err != nil {
		return nil, pathError("open", path, err)
	}
	sa, dacl, err := privateSecurity(user, false)
	if err != nil {
		return nil, pathError("open", path, err)
	}
	access := uint32(windows.READ_CONTROL)
	write := false
	switch flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR) {
	case os.O_RDONLY:
		access |= windows.GENERIC_READ
	case os.O_WRONLY:
		access |= windows.GENERIC_WRITE | windows.WRITE_DAC
		write = true
	case os.O_RDWR:
		access |= windows.GENERIC_READ | windows.GENERIC_WRITE | windows.WRITE_DAC
		write = true
	}
	disposition := uint32(windows.OPEN_EXISTING)
	switch {
	case flag&(os.O_CREATE|os.O_EXCL) == os.O_CREATE|os.O_EXCL:
		disposition = windows.CREATE_NEW
	case flag&os.O_CREATE != 0:
		disposition = windows.OPEN_ALWAYS
	}
	// FILE_SHARE_DELETE lets the audit log rotate a file it holds open.
	handle, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, sa, disposition, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, pathError("open", path, err)
	}
	err = checkHandle(handle, user, opts, false)
	if err == nil && write {
		err = windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	}
	runtime.KeepAlive(sa)
	if err != nil {
		windows.CloseHandle(handle)
		return nil, pathError("open", path, err)
	}
	return os.NewFile(uintptr(handle), path), nil
}

// MkdirAll creates missing parents with inherited ACLs and dir itself with a
// protected, inheritable DACL for the current user. It does not verify an
// existing directory; EnsureDir does.
func MkdirAll(dir string) error {
	if st, err := os.Lstat(dir); err == nil {
		if st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		return pathError("mkdir", dir, syscall.ENOTDIR)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	user, err := currentUser()
	if err != nil {
		return pathError("mkdir", dir, err)
	}
	sa, _, err := privateSecurity(user, true)
	if err != nil {
		return pathError("mkdir", dir, err)
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return pathError("mkdir", dir, err)
	}
	err = windows.CreateDirectory(name, sa)
	runtime.KeepAlive(sa)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return pathError("mkdir", dir, err)
	}
	return nil
}

// EnsureDir creates dir if needed, verifies through an opened handle that it
// is a real directory owned by the current user, and applies the protected,
// inheritable private DACL to that handle.
func EnsureDir(dir string) error {
	if err := MkdirAll(dir); err != nil {
		return err
	}
	user, err := currentUser()
	if err != nil {
		return pathError("open", dir, err)
	}
	sa, dacl, err := privateSecurity(user, true)
	if err != nil {
		return pathError("open", dir, err)
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return pathError("open", dir, err)
	}
	handle, err := windows.CreateFile(name, windows.READ_CONTROL|windows.WRITE_DAC|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return pathError("open", dir, err)
	}
	defer windows.CloseHandle(handle)
	err = checkHandle(handle, user, Options{}, true)
	if err == nil {
		err = windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	}
	runtime.KeepAlive(sa)
	if err != nil {
		return pathError("open", dir, err)
	}
	return nil
}

func currentUser() (*windows.SID, error) {
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return token.User.Sid, nil
}

// privateSecurity returns creation attributes that make the current user the
// owner with sole access, and the DACL for applying to an existing handle. The
// DACL points into the attributes' descriptor; keep sa alive while using it.
func privateSecurity(user *windows.SID, inherit bool) (*windows.SecurityAttributes, *windows.ACL, error) {
	flags := ""
	if inherit {
		flags = "OICI"
	}
	sid := user.String()
	sd, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;" + flags + ";FA;;;" + sid + ")")
	if err != nil {
		return nil, nil, err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return nil, nil, err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return sa, dacl, nil
}

func checkHandle(handle windows.Handle, user *windows.SID, opts Options, wantDir bool) error {
	wrongKind := ErrNotRegular
	if wantDir {
		wrongKind = ErrNotDir
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return wrongKind
	}
	if (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != wantDir {
		return wrongKind
	}
	if !wantDir {
		if kind, err := windows.GetFileType(handle); err != nil || kind != windows.FILE_TYPE_DISK {
			return ErrNotRegular
		}
		if opts.RejectHardLinks && info.NumberOfLinks != 1 {
			return ErrHardLink
		}
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(user) {
		return ErrWrongOwner
	}
	return nil
}

func replace(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	if err = windows.MoveFileEx(source, target, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// Windows has no directory fsync; MOVEFILE_WRITE_THROUGH flushes the rename.
func syncDir(string) error { return nil }
