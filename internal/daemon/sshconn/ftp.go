package sshconn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"time"

	"sshclient/internal/core/accesspolicy"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/netroute"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/fileattrs"
	"sshclient/internal/model/sshdata"
	"sshclient/pkg/ftp"
)

var errFTPNotSupported = errors.New("FTP/FTPS 连接仅支持文件管理，不支持终端、命令执行或端口转发")

func ftpTLSModeForProfile(p vault.Profile) (ftp.TLSMode, error) {
	switch p.Protocol {
	case "ftpes":
		return ftp.TLSExplicit, nil
	case "ftps":
		return ftp.TLSImplicit, nil
	case "ftp":
		if p.HostKeyAlgorithm == "ftps-tls" || p.Port == 990 {
			return ftp.TLSImplicit, nil
		}
		if p.HostKeyAlgorithm == "ftpes-tls" || p.Fingerprint != "" {
			return ftp.TLSExplicit, nil
		}
		return ftp.TLSAuto, nil
	default:
		return ftp.TLSNone, fmt.Errorf("不支持的 FTP 协议模式: %q", p.Protocol)
	}
}

func dialFTP(ctx context.Context, p vault.Profile, upstream *Client) (*Client, error) {
	mode, err := ftpTLSModeForProfile(p)
	if err != nil {
		return nil, err
	}
	handshake, cancelHandshake := context.WithTimeout(ctx, defaultHandshakeTimeout)
	defer cancelHandshake()

	dialFn := func(dialCtx context.Context, _, addr string) (net.Conn, error) {
		if upstream == nil {
			return netroute.Dial(dialCtx, addr, p.Network.Proxy)
		}
		return upstream.SSH.DialContext(dialCtx, "tcp", addr)
	}

	user, pass := p.User, p.Password
	if p.Auth == "anonymous" {
		if user == "" {
			user = "anonymous"
		}
	}
	addr := net.JoinHostPort(p.Host, fmt.Sprint(p.Port))
	ftpClient, err := ftp.Dial(handshake, addr, ftp.Config{
		TLSMode:        mode,
		Username:       user,
		Password:       pass,
		DialContext:    dialFn,
		ServerName:     p.Host,
		TLSFingerprint: p.Fingerprint,
		Timeout:        defaultHandshakeTimeout,
	})
	if err != nil {
		if errors.Is(err, ftp.ErrFingerprintMismatch) {
			return nil, sshdata.ErrHostKeyMismatch
		}
		return nil, err
	}
	client := &Client{FTP: ftpClient, upstream: upstream}
	client.cancel = context.AfterFunc(ctx, client.closeTransport)
	return client, nil
}

// ProbeRouteForProtocol probes either an SSH host key or an FTPS TLS certificate
// (or TCP reachability for plain FTP) along the configured proxy / relay route.
func ProbeRouteForProtocol(parent context.Context, protocol, host string, port int, network connectcfg.Network, relays []vault.Profile) (HostIdentity, error) {
	if !vault.IsFTPProtocol(protocol) {
		return ProbeRoute(parent, host, port, network, relays)
	}
	if err := ValidateTarget(host, port); err != nil {
		return HostIdentity{}, err
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()

	var relay *Client
	var err error
	if len(relays) > 0 {
		relay, err = DialRoute(ctx, relays)
		if err != nil {
			return HostIdentity{}, err
		}
		defer relay.Close()
	}
	dialFn := func(dialCtx context.Context, _, addr string) (net.Conn, error) {
		if relay == nil {
			return netroute.Dial(dialCtx, addr, network.Proxy)
		}
		return relay.SSH.DialContext(dialCtx, "tcp", addr)
	}
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	switch protocol {
	case "ftpes":
		fp, err := ftp.ProbeCertificate(ctx, addr, ftp.TLSExplicit, host, dialFn)
		if err != nil {
			return HostIdentity{}, fmt.Errorf("未能读取 FTPS 服务器证书 %s: %w", addr, err)
		}
		return HostIdentity{Host: host, Port: port, Algorithm: "ftpes-tls", Fingerprint: fp}, nil
	case "ftps":
		fp, err := ftp.ProbeCertificate(ctx, addr, ftp.TLSImplicit, host, dialFn)
		if err != nil {
			return HostIdentity{}, fmt.Errorf("未能读取 FTPS 服务器证书 %s: %w", addr, err)
		}
		return HostIdentity{Host: host, Port: port, Algorithm: "ftps-tls", Fingerprint: fp}, nil
	default:
		// Auto-detect: port 990 -> Implicit FTPS; other ports -> try AUTH TLS, fall back to plain FTP.
		mode, fp, err := ftp.ProbeAuto(ctx, addr, host, dialFn)
		if err != nil {
			return HostIdentity{}, fmt.Errorf("无法连接 FTP 服务器 %s: %w", addr, err)
		}
		switch mode {
		case ftp.TLSImplicit:
			return HostIdentity{Host: host, Port: port, Algorithm: "ftps-tls", Fingerprint: fp}, nil
		case ftp.TLSExplicit:
			return HostIdentity{Host: host, Port: port, Algorithm: "ftpes-tls", Fingerprint: fp}, nil
		default:
			return HostIdentity{Host: host, Port: port, Algorithm: "plain-ftp"}, nil
		}
	}
}

func ftpEntryToFile(e ftp.Entry) File {
	mode := e.Mode
	if e.IsDir {
		mode |= os.ModeDir
	} else if e.IsSymlink {
		mode |= os.ModeSymlink
	}
	return File{
		Modified:  e.ModTime,
		Name:      e.Name,
		Size:      e.Size,
		Directory: e.IsDir,
		Irregular: !e.IsDir && e.IsSymlink,
		Mode:      mode.String(),
	}
}

type ftpFileInfoShim struct {
	e ftp.Entry
}

func (f ftpFileInfoShim) Name() string { return f.e.Name }
func (f ftpFileInfoShim) Size() int64  { return f.e.Size }
func (f ftpFileInfoShim) Mode() os.FileMode {
	mode := f.e.Mode
	if f.e.IsDir {
		mode |= os.ModeDir
	} else if f.e.IsSymlink {
		mode |= os.ModeSymlink
	}
	return mode
}
func (f ftpFileInfoShim) ModTime() time.Time { return f.e.ModTime }
func (f ftpFileInfoShim) IsDir() bool        { return f.e.IsDir }
func (f ftpFileInfoShim) Sys() any           { return nil }

func ftpEntryToSnapshot(e ftp.Entry) fileattrs.Snapshot {
	return fileattrs.FromStatWithOwnership(ftpFileInfoShim{e: e}, e.UID, e.GID, e.HasOwner)
}

func (c *Client) ftpList(ctx context.Context, p string) ([]File, error) {
	entries, err := c.FTP.List(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]File, 0, len(entries))
	for _, e := range entries {
		out = append(out, ftpEntryToFile(e))
	}
	return out, nil
}

func (c *Client) ftpFileInfo(ctx context.Context, p string) (fileattrs.Info, error) {
	e, err := c.FTP.Stat(ctx, p)
	if err != nil {
		return fileattrs.Info{}, err
	}
	info := fileattrs.Info{
		Snapshot: ftpEntryToSnapshot(e),
		Name:     e.Name,
		Note:     "FTP 服务器属性以服务端返回为准，部分服务器不支持修改权限或属主",
	}
	if e.Owner != "" {
		info.Users = []fileattrs.Account{{ID: e.UID, Name: e.Owner}}
	}
	if e.Group != "" {
		info.Groups = []fileattrs.Account{{ID: e.GID, Name: e.Group}}
	}
	return info, nil
}

func (c *Client) ftpSetFileAttributes(ctx context.Context, p string, change fileattrs.Change) (fileattrs.Info, error) {
	if p == "/" {
		return fileattrs.Info{}, errors.New("不能修改根目录属性")
	}
	if err := change.Validate(); err != nil {
		return fileattrs.Info{}, err
	}
	e, err := c.FTP.Stat(ctx, p)
	if err != nil {
		return fileattrs.Info{}, err
	}
	info := fileattrs.Info{Snapshot: ftpEntryToSnapshot(e), Name: e.Name}
	if e.IsSymlink {
		return info, errors.New("仅修改普通文件和目录的属性；符号链接请选择真实目标")
	}
	if change.SetUID || change.SetGID {
		return info, errors.New("FTP 协议不支持修改文件属主或属组")
	}
	if change.SetMode {
		if err := c.FTP.Chmod(ctx, p, change.Mode); err != nil {
			if errors.Is(err, ftp.ErrNotSupported) {
				return info, errors.New("该 FTP 服务器不支持修改文件权限（SITE CHMOD）")
			}
			return info, err
		}
		if updated, err := c.FTP.Stat(ctx, p); err == nil {
			info.Snapshot = ftpEntryToSnapshot(updated)
		} else {
			info.Snapshot.Mode = change.Mode
		}
	}
	return info, nil
}

func (c *Client) ftpMutate(ctx context.Context, kind, p, destination string, mode uint32) error {
	switch kind {
	case "mkdir":
		return c.FTP.MakeDir(ctx, p)
	case "remove":
		st, err := c.FTP.Stat(ctx, p)
		if err != nil {
			return err
		}
		if st.IsDir {
			if err := c.FTP.RemoveDir(ctx, p); err != nil {
				return fmt.Errorf("%w: %w", sshdata.ErrDirectoryNotRemovable, err)
			}
			return nil
		}
		return c.FTP.RemoveFile(ctx, p)
	case "rename":
		if _, err := c.FTP.Stat(ctx, destination); err == nil {
			return errors.New("目标已存在，请使用新名称")
		} else if !errors.Is(err, ftp.ErrNotFound) {
			return err
		}
		return c.FTP.Rename(ctx, p, destination)
	case "chmod":
		if mode > 0o777 {
			return errors.New("权限超出范围")
		}
		st, err := c.FTP.Stat(ctx, p)
		if err != nil {
			return err
		}
		if st.IsSymlink {
			return errors.New("请直接选择目标文件，不修改符号链接权限")
		}
		if err := c.FTP.Chmod(ctx, p, mode); err != nil {
			if errors.Is(err, ftp.ErrNotSupported) {
				return errors.New("该 FTP 服务器不支持修改文件权限（SITE CHMOD）")
			}
			return err
		}
		return nil
	default:
		return errors.New("不支持的文件操作")
	}
}

func (c *Client) ftpDownload(ctx context.Context, p string, w io.Writer) error {
	st, err := c.FTP.Stat(ctx, p)
	if err != nil {
		return err
	}
	if st.IsDir || st.IsSymlink {
		return errors.New("只能读取普通文件")
	}
	return c.FTP.Retr(ctx, p, 0, w)
}

func (c *Client) ftpUpload(ctx context.Context, p string, r io.Reader, expectedHash string) error {
	if _, err := c.FTP.Stat(ctx, p); err == nil {
		return errors.New("目标已存在，拒绝直接覆盖")
	} else if !errors.Is(err, ftp.ErrNotFound) {
		return err
	}
	tmp := path.Join(path.Dir(p), ".ssh-upload-"+vault.ShortID())
	h := sha256.New()
	if err := c.FTP.Stor(ctx, tmp, io.TeeReader(r, h)); err != nil {
		_ = c.FTP.RemoveFile(ctx, tmp)
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != expectedHash {
		_ = c.FTP.RemoveFile(ctx, tmp)
		return errors.New("上传内容与批准的文件指纹不一致")
	}
	if err := c.FTP.Rename(ctx, tmp, p); err != nil {
		_ = c.FTP.RemoveFile(ctx, tmp)
		return fmt.Errorf("提交上传文件失败: %w", err)
	}
	return nil
}

// ftpReplace provides safe optimistic-locking editor save over FTP:
// verifies original content hash, saves backup copy, uploads new content to a
// temp file, verifies new hash, and swaps into target.
func (c *Client) ftpReplace(ctx context.Context, p string, r io.Reader, newHash, oldHash string) (string, error) {
	info, err := c.FTP.Stat(ctx, p)
	if err != nil {
		return "", err
	}
	if info.IsDir || info.IsSymlink {
		return "", errors.New("仅允许覆盖普通文件，拒绝目录或符号链接")
	}

	var origBuf bytes.Buffer
	origHash := sha256.New()
	if err := c.FTP.Retr(ctx, p, 0, io.MultiWriter(&origBuf, origHash)); err != nil {
		return "", err
	}
	if hex.EncodeToString(origHash.Sum(nil)) != oldHash {
		return "", errors.New("远程文件已发生变化，请重新读取后再保存")
	}

	tmp := path.Join(path.Dir(p), ".ssh-edit-"+vault.ShortID())
	h := sha256.New()
	if err := c.FTP.Stor(ctx, tmp, io.TeeReader(r, h)); err != nil {
		_ = c.FTP.RemoveFile(ctx, tmp)
		return "", err
	}
	if hex.EncodeToString(h.Sum(nil)) != newHash {
		_ = c.FTP.RemoveFile(ctx, tmp)
		return "", errors.New("新内容与批准的指纹不一致")
	}

	backup := path.Join(path.Dir(p), "."+path.Base(p)+".ssh-backup-"+vault.ShortID())
	if err := c.FTP.Stor(ctx, backup, bytes.NewReader(origBuf.Bytes())); err != nil {
		_ = c.FTP.RemoveFile(ctx, tmp)
		return "", fmt.Errorf("创建远端备份失败: %w", err)
	}

	// Replace target: try direct RNFR/RNTO first; some FTP servers reject
	// renaming over an existing file, so fall back to removing target then renaming.
	if err := c.FTP.Rename(ctx, tmp, p); err != nil {
		if delErr := c.FTP.RemoveFile(ctx, p); delErr != nil {
			_ = c.FTP.RemoveFile(ctx, tmp)
			return "", fmt.Errorf("提交保存失败，旧文件副本保留于 %q: %w", backup, err)
		}
		if renErr := c.FTP.Rename(ctx, tmp, p); renErr != nil {
			return "", fmt.Errorf("提交结果未确认，旧文件副本保留于 %q: %w", backup, renErr)
		}
	}
	if info.Mode.Perm() != 0 {
		_ = c.FTP.Chmod(ctx, p, uint32(info.Mode.Perm()))
	}
	return backup, nil
}

func (c *Client) ftpPrepareUpload(ctx context.Context, p, id, expected string, size int64, createOnly bool) (*UploadSession, error) {
	if err := remotePath(p); err != nil {
		return nil, err
	}
	if !transferID.MatchString(id) || size < 0 || !validHash(expected) {
		return nil, errors.New("续传标识、大小或文件指纹无效")
	}
	u := &UploadSession{
		ftpClient: c.FTP,
		ftpCtx:    ctx,
		target:    p,
		part:      path.Join(path.Dir(p), ".ssh-part-"+id),
		hash:      sha256.New(),
		Meta:      TransferMeta{Size: size, Hash: expected},
	}

	if info, err := c.FTP.Stat(ctx, p); err == nil {
		if info.IsDir || info.IsSymlink {
			return nil, errors.New("远程目标不是普通文件，不能覆盖")
		}
		if createOnly || info.Size != size {
			return nil, sshdata.ErrUploadTargetExists
		}
		if err := c.FTP.Retr(ctx, p, 0, u.hash); err != nil {
			return nil, err
		}
		if hex.EncodeToString(u.hash.Sum(nil)) != expected {
			return nil, sshdata.ErrUploadTargetExists
		}
		u.Meta.Offset = size
		u.Meta.PrefixHash = expected
		u.complete = true
		return u, nil
	} else if !errors.Is(err, ftp.ErrNotFound) {
		return nil, err
	}

	if !createOnly {
		if info, err := c.FTP.Stat(ctx, u.part); err == nil {
			if info.IsDir || info.IsSymlink || info.Size > size {
				return nil, errors.New("远程部分文件类型或大小不匹配")
			}
			if info.Size > 0 {
				if err := c.FTP.Retr(ctx, u.part, 0, u.hash); err != nil {
					return nil, err
				}
				u.Meta.Offset = info.Size
			}
		} else if !errors.Is(err, ftp.ErrNotFound) {
			return nil, err
		}
	}
	u.Meta.PrefixHash = hex.EncodeToString(u.hash.Sum(nil))
	return u, nil
}

func (u *UploadSession) finishFTP(r io.Reader) error {
	if u.complete {
		var b [1]byte
		n, e := r.Read(b[:])
		if n != 0 || e != io.EOF {
			return errors.New("已完成文件不接受额外数据")
		}
		return nil
	}
	remaining := u.Meta.Size - u.Meta.Offset
	var written int64
	counted := io.TeeReader(io.LimitReader(r, remaining), countWriter{&written, u.hash})
	if err := u.ftpClient.StorFrom(u.ftpCtx, u.part, u.Meta.Offset, counted); err != nil {
		return err
	}
	if written != remaining {
		return fmt.Errorf("传输中断，已保留 %d 字节供续传", u.Meta.Offset+written)
	}
	var extra [1]byte
	nextra, e := r.Read(extra[:])
	if nextra != 0 || e != io.EOF {
		return errors.New("收到超出批准大小的数据")
	}
	if hex.EncodeToString(u.hash.Sum(nil)) != u.Meta.Hash {
		return errors.New("上传校验失败，部分文件已保留")
	}
	if _, err := u.ftpClient.Stat(u.ftpCtx, u.target); err == nil {
		return sshdata.ErrUploadTargetExists
	}
	if err := u.ftpClient.Rename(u.ftpCtx, u.part, u.target); err != nil {
		return fmt.Errorf("无覆盖提交失败，部分文件已保留: %w", err)
	}
	return nil
}

type countWriter struct {
	n *int64
	w io.Writer
}

func (cw countWriter) Write(p []byte) (int, error) {
	n, err := cw.w.Write(p)
	*cw.n += int64(n)
	return n, err
}

var errPrefixDone = errors.New("ftp prefix read complete")

func (c *Client) ftpPrepareDownload(ctx context.Context, p string, offset int64, prefix, expected string, hashFirst bool) (*DownloadSession, error) {
	if err := remotePath(p); err != nil {
		return nil, err
	}
	if offset < 0 || (offset > 0 && !validHash(prefix)) || (expected != "" && !validHash(expected)) {
		return nil, errors.New("下载续传参数无效")
	}
	info, err := c.FTP.Stat(ctx, p)
	if err != nil {
		return nil, err
	}
	if info.IsDir || info.IsSymlink || offset > info.Size {
		return nil, errors.New("文件类型或续传位置不匹配")
	}
	d := &DownloadSession{
		ftpClient: c.FTP,
		ftpCtx:    ctx,
		ftpPath:   p,
	}

	if expected != "" || hashFirst {
		// Single pass: verify both the prefix (when offset > 0) and full hash
		// without interrupting the FTP control stream.
		prefixH := sha256.New()
		fullH := sha256.New()
		pw := &prefixAndFullWriter{limit: offset, prefixH: prefixH, fullH: fullH}
		if err := c.FTP.Retr(ctx, p, 0, pw); err != nil {
			return nil, err
		}
		if pw.total != info.Size {
			return nil, errors.New("远程文件在校验时发生变化")
		}
		ph := hex.EncodeToString(prefixH.Sum(nil))
		if offset > 0 && ph != prefix {
			return nil, errors.New("下载部分内容与远端前缀不同，拒绝混合文件")
		}
		full := hex.EncodeToString(fullH.Sum(nil))
		if expected != "" && full != expected {
			return nil, errors.New("远程文件内容已变化，请新建下载任务")
		}
		d.Meta = TransferMeta{Size: info.Size, Offset: offset, PrefixHash: ph, Hash: full}
		return d, nil
	}

	h := sha256.New()
	if offset > 0 {
		// Stop the data connection after reading `offset` bytes without
		// canceling the control socket, so Retr reads the server's 226/426
		// reply cleanly and keeps the control channel synchronized.
		pw := &limitHashWriter{limit: offset, h: h}
		err := c.FTP.Retr(ctx, p, 0, pw)
		if err != nil && !errors.Is(err, errPrefixDone) {
			return nil, err
		}
		if pw.written < offset {
			return nil, errors.New("远程文件长度小于预期续传位置")
		}
		ph := hex.EncodeToString(h.Sum(nil))
		if ph != prefix {
			return nil, errors.New("下载部分内容与远端前缀不同，拒绝混合文件")
		}
		d.Meta = TransferMeta{Size: info.Size, Offset: offset, PrefixHash: ph}
	} else {
		d.Meta = TransferMeta{Size: info.Size, Offset: 0, PrefixHash: hex.EncodeToString(h.Sum(nil))}
	}
	d.hash = h
	return d, nil
}

type prefixAndFullWriter struct {
	limit   int64
	total   int64
	prefixH io.Writer
	fullH   io.Writer
}

func (w *prefixAndFullWriter) Write(p []byte) (int, error) {
	if w.total < w.limit {
		rem := w.limit - w.total
		part := p
		if int64(len(part)) > rem {
			part = p[:rem]
		}
		_, _ = w.prefixH.Write(part)
	}
	n, err := w.fullH.Write(p)
	w.total += int64(n)
	return n, err
}

type limitHashWriter struct {
	limit   int64
	written int64
	h       io.Writer
}

func (l *limitHashWriter) Write(p []byte) (int, error) {
	rem := l.limit - l.written
	if rem <= 0 {
		return 0, errPrefixDone
	}
	chunk := p
	if int64(len(chunk)) > rem {
		chunk = p[:rem]
	}
	n, err := l.h.Write(chunk)
	l.written += int64(n)
	if l.written >= l.limit {
		return n, errPrefixDone
	}
	return n, err
}

func (d *DownloadSession) copyFTP(w io.Writer) error {
	remaining := d.Meta.Size - d.Meta.Offset
	var written int64
	dst := io.Writer(countWriter{&written, w})
	if d.hash != nil {
		dst = io.MultiWriter(dst, d.hash)
	}
	if err := d.ftpClient.Retr(d.ftpCtx, d.ftpPath, d.Meta.Offset, dst); err != nil {
		return err
	}
	if written < remaining {
		return io.ErrUnexpectedEOF
	}
	if written > remaining {
		return errors.New("远程文件在传输时变长，请新建下载任务")
	}
	if d.hash != nil {
		d.Meta.Hash = hex.EncodeToString(d.hash.Sum(nil))
		d.hash = nil
	}
	return nil
}

func (c *Client) ftpCheckProtectedPaths(paths, protected []string, mutation bool) error {
	if len(paths) == 0 {
		return nil
	}
	if len(protected) == 0 {
		protected = (accesspolicy.Policy{}).Paths()
	}
	check := accesspolicy.CheckReadPaths
	if mutation {
		check = accesspolicy.CheckPaths
	}
	cleaned := make([]string, 0, len(paths))
	for _, target := range paths {
		if err := remotePath(target); err != nil {
			return err
		}
		cleaned = append(cleaned, target)
	}
	return check(cleaned, protected)
}

func (c *Client) ftpCheckAllowedPaths(paths []string, root string) error {
	if len(paths) == 0 {
		return nil
	}
	if root == "" {
		return approval.ErrDenied
	}
	if err := remotePath(root); err != nil {
		return err
	}
	for _, target := range paths {
		if err := remotePath(target); err != nil {
			return err
		}
		if root == "/" {
			continue
		}
		if target != root && !strings.HasPrefix(target, root+"/") {
			return approval.ErrDenied
		}
	}
	return nil
}
