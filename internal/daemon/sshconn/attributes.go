package sshconn

import (
	"context"
	"errors"
	"os"
	"sshclient/internal/model/fileattrs"

	"github.com/pkg/sftp"
)

// remoteSnapshot reads ownership from the SFTP attribute record. The vendored
// client does not expose the record's UIDGID flag, so a decoded record is
// treated as carrying ownership.
func remoteSnapshot(f os.FileInfo) fileattrs.Snapshot {
	if stat, ok := f.Sys().(*sftp.FileStat); ok && stat != nil {
		return fileattrs.FromStatWithOwnership(f, stat.UID, stat.GID, true)
	}
	return fileattrs.FromStat(f)
}

func (c *Client) FileInfo(ctx context.Context, p string) (fileattrs.Info, error) {
	return c.fileInfo(ctx, p, true)
}

func (c *Client) FileInfoBasic(ctx context.Context, p string) (fileattrs.Info, error) {
	return c.fileInfo(ctx, p, false)
}

func (c *Client) fileInfo(ctx context.Context, p string, accounts bool) (fileattrs.Info, error) {
	if err := remotePath(p); err != nil {
		return fileattrs.Info{}, err
	}
	if c.FTP != nil {
		return c.ftpFileInfo(ctx, p)
	}
	s, err := sftp.NewClient(c.SSH)
	if err != nil {
		return fileattrs.Info{}, err
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	st, err := s.Lstat(p)
	if err != nil {
		return fileattrs.Info{}, err
	}
	info := fileattrs.Info{Snapshot: remoteSnapshot(st), Name: st.Name()}
	if !accounts {
		return info, ctx.Err()
	}
	for _, target := range []struct {
		path string
		into *[]fileattrs.Account
	}{{"/etc/passwd", &info.Users}, {"/etc/group", &info.Groups}} {
		f, e := s.Open(target.path)
		if e != nil {
			info.Note = "部分账户名称不可用，可填写数字 UID/GID"
			continue
		}
		*target.into, e = fileattrs.Accounts(f)
		f.Close()
		if e != nil {
			info.Note = "部分账户名称不可用，可填写数字 UID/GID"
		}
	}
	if err = ctx.Err(); err != nil {
		return fileattrs.Info{}, err
	}
	return info, nil
}

func (c *Client) SetFileAttributes(ctx context.Context, p string, change fileattrs.Change) (fileattrs.Info, error) {
	if err := remotePath(p); err != nil {
		return fileattrs.Info{}, err
	}
	if c.FTP != nil {
		return c.ftpSetFileAttributes(ctx, p, change)
	}
	if p == "/" {
		return fileattrs.Info{}, errors.New("不能修改根目录属性")
	}
	if err := change.Validate(); err != nil {
		return fileattrs.Info{}, err
	}
	s, err := sftp.NewClient(c.SSH)
	if err != nil {
		return fileattrs.Info{}, err
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	st, err := s.Lstat(p)
	if err != nil {
		return fileattrs.Info{}, err
	}
	info := fileattrs.Info{Snapshot: remoteSnapshot(st), Name: st.Name()}
	if !st.Mode().IsRegular() && !st.IsDir() {
		return info, errors.New("仅修改普通文件和目录的属性；符号链接请选择真实目标")
	}
	if info.Snapshot != change.Expected {
		return info, errors.New("文件属性已变化，请重新核对后保存")
	}
	f, err := s.Open(p)
	if err != nil {
		return info, err
	}
	defer f.Close()
	info.Snapshot, err = fileattrs.ApplyWith(f, change, remoteSnapshot)
	return info, err
}
