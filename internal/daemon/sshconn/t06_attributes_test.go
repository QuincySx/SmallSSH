package sshconn

import (
	"os"
	"testing"
	"time"

	"sshclient/internal/shared/fileattrs"

	"github.com/pkg/sftp"
)

type sftpStatInfo struct {
	mode os.FileMode
	sys  any
}

func (f *sftpStatInfo) Name() string       { return "example" }
func (f *sftpStatInfo) Size() int64        { return 8 }
func (f *sftpStatInfo) Mode() os.FileMode  { return f.mode }
func (f *sftpStatInfo) ModTime() time.Time { return time.Unix(10, 0) }
func (f *sftpStatInfo) IsDir() bool        { return f.mode.IsDir() }
func (f *sftpStatInfo) Sys() any           { return f.sys }

type sftpStatHandle struct {
	info    *sftpStatInfo
	changes int
}

func (h *sftpStatHandle) Stat() (os.FileInfo, error) { return h.info, nil }
func (h *sftpStatHandle) Chown(uid, gid int) error {
	h.changes++
	h.info.sys = &sftp.FileStat{UID: uint32(uid), GID: uint32(gid)}
	h.info.mode &^= os.ModeSetuid | os.ModeSetgid
	return nil
}
func (h *sftpStatHandle) Chmod(mode os.FileMode) error {
	h.changes++
	h.info.mode = mode | h.info.mode&os.ModeType
	return nil
}

func TestRemoteSnapshotReadsSFTPOwnership(t *testing.T) {
	info := &sftpStatInfo{mode: os.ModeSetuid | 0750, sys: &sftp.FileStat{UID: 1000, GID: 100}}
	s := remoteSnapshot(info)
	if !s.Valid || !s.OwnershipKnown || s.UID != 1000 || s.GID != 100 || s.Mode != 04750 || s.Size != 8 {
		t.Fatal("SFTP ownership lost", s)
	}
	if local := fileattrs.FromStat(info); local.OwnershipKnown || local == s {
		t.Fatal("frontend reader decoded an SFTP record", local)
	}
	for _, sys := range []any{nil, (*sftp.FileStat)(nil)} {
		info.sys = sys
		if s := remoteSnapshot(info); s.OwnershipKnown || s.UID != 0 || s.GID != 0 {
			t.Fatal("missing SFTP record produced ownership", sys, s)
		}
	}
}

func TestRemoteAttributeChangeKeepsSFTPSnapshotThroughApply(t *testing.T) {
	h := &sftpStatHandle{info: &sftpStatInfo{mode: os.ModeSetuid | 0750, sys: &sftp.FileStat{UID: 1000, GID: 100}}}
	change := fileattrs.Change{Expected: remoteSnapshot(h.info), SetUID: true, UID: 0, SetMode: true, Mode: 0640}
	after, err := fileattrs.ApplyWith(h, change, remoteSnapshot)
	if err != nil || !after.OwnershipKnown || after.UID != 0 || after.GID != 100 || after.Mode != 0640 || h.changes != 2 {
		t.Fatal(after, err)
	}
	if _, err := fileattrs.Apply(h, fileattrs.Change{Expected: after, SetMode: true, Mode: 0600}); err == nil || h.changes != 2 {
		t.Fatal("local reader accepted an SFTP snapshot", err)
	}
}
