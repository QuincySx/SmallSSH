// Package transfer persists resumable jobs without storing credentials or grants.
package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/sshdata"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/client"
	"sync"
	"time"
)

type Job struct {
	Route           connectcfg.RouteSelection `json:"route,omitzero"`
	ID              string                    `json:"id"`
	Host            string                    `json:"host"`
	Direction       string                    `json:"direction"`
	Local           string                    `json:"local"`
	Remote          string                    `json:"remote"`
	Hash            string                    `json:"hash"`
	Size            int64                     `json:"size"`
	Bytes           int64                     `json:"bytes"`
	Speed           float64                   `json:"speed"`
	State           string                    `json:"state"`
	Error           string                    `json:"error,omitempty"`
	RequestID       string                    `json:"requestId,omitempty"`
	Created         time.Time                 `json:"created"`
	Directory       bool                      `json:"directory,omitempty"`
	ParentID        string                    `json:"parentId,omitempty"`
	Endpoint        string                    `json:"endpoint,omitempty"`
	HostFingerprint string                    `json:"hostFingerprint,omitempty"`
	Backup          string                    `json:"backup,omitempty"`
	Phase           string                    `json:"phase,omitempty"`
	FilesDone       int                       `json:"filesDone,omitempty"`
	FilesTotal      int                       `json:"filesTotal,omitempty"`
}
type Manager struct {
	dir    string
	client client.Client
	mu     sync.Mutex
	active map[string]context.CancelFunc
	live   map[string]Job
}

func (j Job) checkTarget(actual approval.Operation) error {
	if actual.Host != j.Host || actual.Route != j.Route || j.Endpoint != "" && actual.Endpoint != j.Endpoint || j.HostFingerprint != "" && actual.HostFingerprint != j.HostFingerprint {
		return errors.New("连接目标已变化，请重新创建传输任务")
	}
	return nil
}

var validID = regexp.MustCompile(`^[A-Za-z0-9_-]{24}$`)

func New(dir string) *Manager {
	return NewWithClient(client.Client{Dir: dir})
}

// NewWithClient lets a CLI transfer use its explicitly selected delegated
// session. Desktop owner operations keep their existing proof path.
func NewWithClient(c client.Client) *Manager {
	return &Manager{dir: filepath.Join(c.Dir, "transfers"), client: c, active: map[string]context.CancelFunc{}, live: map[string]Job{}}
}
func (m *Manager) jobDir(id string) string { return filepath.Join(m.dir, id) }
func (m *Manager) save(j Job) error {
	d := m.jobDir(j.ID)
	if e := localipc.Prepare(d); e != nil {
		return e
	}
	b, e := json.Marshal(j)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(d, ".state-")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(name, filepath.Join(d, "state.json"))
}
func (m *Manager) read(id string) (Job, error) {
	if !validID.MatchString(id) {
		return Job{}, errors.New("无效传输 ID")
	}
	f, e := os.Open(filepath.Join(m.jobDir(id), "state.json"))
	if e != nil {
		return Job{}, e
	}
	defer f.Close()
	return readJob(f, id)
}

func readJob(r io.Reader, id string) (Job, error) {
	var j Job
	if e := json.NewDecoder(io.LimitReader(r, 65537)).Decode(&j); e != nil {
		return j, e
	}
	if err := j.Route.Validate(); err != nil {
		return j, err
	}
	if j.ID != id || (j.Direction != "upload" && j.Direction != "download") || !filepath.IsAbs(j.Local) || j.Size < 0 || j.Directory && j.ParentID != "" || j.ParentID != "" && !validID.MatchString(j.ParentID) {
		return j, errors.New("传输记录无效")
	}
	return j, nil
}
func (m *Manager) Add(host, direction, local, remote string, route ...connectcfg.RouteSelection) (Job, error) {
	return m.AddContext(context.Background(), host, direction, local, remote, route...)
}

// AddContext allows a closing session to stop hashing a large upload before it is queued.
func (m *Manager) AddContext(ctx context.Context, host, direction, local, remote string, route ...connectcfg.RouteSelection) (Job, error) {
	return m.add(ctx, Job{Host: host, Direction: direction, Local: local, Remote: remote}, route)
}

// AddUploadContext keeps the selected server identity from the first saved queue entry.
func (m *Manager) AddUploadContext(ctx context.Context, host, local, remote, endpoint, fingerprint string, route connectcfg.RouteSelection) (Job, error) {
	return m.add(ctx, Job{Host: host, Direction: "upload", Local: local, Remote: remote, Endpoint: endpoint, HostFingerprint: fingerprint}, []connectcfg.RouteSelection{route})
}

type uploadHashWriter struct {
	ctx context.Context
	io.Writer
}

func (w uploadHashWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.Writer.Write(p)
}

func (m *Manager) add(ctx context.Context, j Job, route []connectcfg.RouteSelection) (Job, error) {
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	if j.Host == "" || (j.Direction != "upload" && j.Direction != "download") {
		return Job{}, errors.New("请选择服务器和传输方向")
	}
	abs, e := filepath.Abs(j.Local)
	if e != nil {
		return Job{}, e
	}
	j.ID, j.State, j.Created, j.Local = vault.ShortID(), "queued", time.Now().UTC(), abs
	if len(route) != 0 {
		j.Route = route[0]
	}
	if err := j.Route.Validate(); err != nil {
		return Job{}, err
	}
	if j.Direction == "upload" {
		if j.Directory {
			st, e := os.Lstat(abs)
			if e != nil {
				return j, e
			}
			if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
				return j, errors.New("本地源不是普通目录；不会跟随符号链接")
			}
		} else {
			f, e := os.Open(abs)
			if e != nil {
				return j, e
			}
			defer f.Close()
			st, e := f.Stat()
			if e != nil {
				return j, e
			}
			if !st.Mode().IsRegular() {
				return j, errors.New("只能上传普通文件")
			}
			j.Size = st.Size()
			h := sha256.New()
			if _, e = io.Copy(uploadHashWriter{ctx, h}, f); e != nil {
				return j, e
			}
			j.Hash = hex.EncodeToString(h.Sum(nil))
		}
	} else {
		if _, e = os.Lstat(abs); e == nil {
			return j, errors.New("本地目标已存在，不会覆盖")
		}
		if !os.IsNotExist(e) {
			return j, e
		}
	}
	if e = localipc.Prepare(m.dir); e != nil {
		return j, e
	}
	release, e := m.lockMetadata(ctx)
	if e != nil {
		return j, e
	}
	defer release()
	if e = ctx.Err(); e != nil {
		return j, e
	}
	if e = m.save(j); e != nil {
		return j, e
	}
	return j, nil
}

func (m *Manager) List() []Job {
	out, _ := m.ListContext(context.Background())
	return out
}

// ListContext allows a desktop session to abandon the scan on lock, including
// waits for the metadata lock. A partial listing must not replace the last one.
func (m *Manager) ListContext(ctx context.Context) ([]Job, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := []Job{}
	entries, err := os.ReadDir(m.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !e.IsDir() || !validID.MatchString(e.Name()) {
			continue
		}
		j, err := m.Lookup(ctx, e.Name())
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				m.reclaimTombstone(ctx, e.Name())
			}
			continue
		}
		if j.ParentID == "" {
			out = append(out, j)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, nil
}

// Lookup has the same live progress and interrupted-job semantics as List,
// without reading the directory or unrelated jobs.
func (m *Manager) Lookup(ctx context.Context, id string) (Job, error) {
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	j, err := m.read(id)
	if err != nil {
		return Job{}, err
	}
	m.mu.Lock()
	current, live := m.live[id]
	m.mu.Unlock()
	if live {
		return current, nil
	}
	if j.State == "running" || j.State == "waiting" {
		if release, err := m.lockJob(ctx, id); err == nil {
			// A writer could have completed between our read and taking the lock.
			j, err = m.read(id)
			release()
			if err != nil {
				return Job{}, err
			}
			if j.State == "running" || j.State == "waiting" {
				j.State, j.Speed, j.Error = "paused", 0, "上次传输未完成，可继续"
			}
		}
	}
	return j, ctx.Err()
}

func (m *Manager) Pause(id string) {
	if !validID.MatchString(id) {
		return
	}
	m.mu.Lock()
	stop := m.active[id]
	m.mu.Unlock()
	if stop != nil {
		stop()
		return
	}
	// Desktop and CLI may be separate processes. A private stop marker only
	// reduces authority; it carries no ticket and cannot approve an operation.
	_ = os.WriteFile(filepath.Join(m.jobDir(id), "pause.request"), nil, 0600)
}
func (m *Manager) PauseAll() {
	m.mu.Lock()
	stops := make([]context.CancelFunc, 0, len(m.active))
	for _, stop := range m.active {
		stops = append(stops, stop)
	}
	m.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
}
func (m *Manager) Run(parent context.Context, id, label string) (err error) {
	return m.run(parent, id, label, nil)
}

// RunWithOwner is only used by a human-facing in-process frontend. The public
// CLI Run path never obtains an owner session and still waits for approval.
func (m *Manager) RunWithOwner(parent context.Context, id, label string, owner client.OwnerProof) error {
	if !client.HasOwnerProof(owner) {
		return errors.New("保险库已锁定")
	}
	return m.run(parent, id, label, owner)
}

// ReplaceUploadWithOwner applies a one-time confirmation to an exact failed
// upload. Subsequent retries always go through ordinary no-clobber upload.
func (m *Manager) ReplaceUploadWithOwner(ctx context.Context, job Job, originalHash, label string, owner client.OwnerProof) error {
	if !client.HasOwnerProof(owner) || job.Direction != "upload" || job.State != "error" ||
		job.Error != sshdata.ErrUploadTargetExists.Error() || job.Endpoint == "" || job.HostFingerprint == "" || originalHash == "" {
		return errors.New("覆盖确认无效，请重新上传")
	}
	return m.run(ctx, job.ID, label, owner, runOptions{replacement: &uploadReplacement{job: job, originalHash: originalHash}})
}

type uploadReplacement struct {
	job          Job
	originalHash string
}

// freshUploadFallback reports whether a refused resumed upload may be retried as
// a bounded first-time upload: never for the owner, never for a download.
func freshUploadFallback(kind string, owner client.OwnerProof, direction string, err error) bool {
	return kind == "put-resume" && !client.HasOwnerProof(owner) && direction == "upload" && errors.Is(err, client.ErrAutomationPolicy)
}

type runOptions struct {
	root        *os.Root
	base        string
	progress    func(Job)
	replacement *uploadReplacement
}

func (m *Manager) run(parent context.Context, id, label string, owner client.OwnerProof, options ...runOptions) (err error) {
	if !validID.MatchString(id) {
		return errors.New("无效传输 ID")
	}
	release, e := m.lockJob(parent, id)
	if e != nil {
		return errors.New("该任务正在另一处运行")
	}
	defer release()
	j, e := m.read(id)
	if e != nil {
		return e
	}
	if d := m.client.Delegation; d != nil && d.Permission == approval.MaintenancePermission {
		if j.Direction != "download" || j.Host != d.Host || !approval.WithinRoot(d.ReadRoot, j.Remote) || j.Endpoint != d.Endpoint || j.HostFingerprint != d.HostFingerprint {
			return errors.New("备份任务不在本次维护范围或服务器身份已变化")
		}
	}
	if j.Route.Temporary() && !client.HasOwnerProof(owner) {
		return errors.New("本次线路传输需由已解锁的桌面继续")
	}
	parent = client.WithRoute(parent, j.Host, j.Route)
	var option runOptions
	if len(options) != 0 {
		option = options[0]
	}
	if option.replacement != nil && j != option.replacement.job {
		return errors.New("传输任务已变化，请重新确认")
	}
	if j.State == "done" {
		return nil
	}
	if j.ParentID != "" && option.root == nil {
		return errors.New("目录内文件只能从所属下载任务继续")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	m.mu.Lock()
	m.active[id] = cancel
	m.live[id] = j
	m.mu.Unlock()
	stopPath := filepath.Join(m.jobDir(id), "pause.request")
	_ = os.Remove(stopPath)
	watchDone := make(chan struct{})
	defer close(watchDone)
	go func() {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-watchDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, e := os.Stat(stopPath); e == nil {
					_ = os.Remove(stopPath)
					cancel()
					return
				}
			}
		}
	}()
	defer func() { m.mu.Lock(); delete(m.active, id); delete(m.live, id); m.mu.Unlock() }()
	update := func(flush bool) error {
		m.mu.Lock()
		m.live[id] = j
		m.mu.Unlock()
		if option.progress != nil {
			option.progress(j)
		}
		if flush {
			return m.save(j)
		}
		return nil
	}
	defer func() {
		j.Speed = 0
		if err != nil {
			j.Error = err.Error()
			j.State = "error"
			if ctx.Err() != nil {
				j.State = "paused"
				j.Error = "已暂停，部分文件已保留"
			}
		} else {
			j.State = "done"
			j.Bytes = j.Size
			j.Error = ""
		}
		if e := update(true); err == nil && e != nil {
			err = e
		}
	}()
	if j.Directory {
		if j.Direction == "upload" {
			return m.uploadDirectory(ctx, &j, label, owner, update)
		}
		return m.downloadDirectory(ctx, &j, label, owner, update)
	}
	var local *os.File
	var offset int64
	prefix := ""
	var part, localName string
	var root *os.Root
	if j.Direction == "upload" {
		if option.root != nil {
			if localName, e = filepath.Rel(option.base, j.Local); e != nil || !filepath.IsLocal(localName) {
				return errors.New("目录上传路径越界")
			}
			st, statErr := option.root.Lstat(localName)
			if statErr != nil {
				return statErr
			}
			if !st.Mode().IsRegular() {
				return errors.New("只能上传普通文件")
			}
			local, e = option.root.Open(localName)
		} else {
			local, e = os.Open(j.Local)
		}
		if e != nil {
			return e
		}
		defer local.Close()
		st, e := local.Stat()
		if e != nil {
			return e
		}
		if st.Size() != j.Size {
			return errors.New("本地源文件大小已变化，请新建任务")
		}
	} else {
		// Every local name is resolved inside a root, so a replaced parent or
		// partial path cannot redirect writes, commits or removals elsewhere.
		root = option.root
		if root == nil {
			if root, e = os.OpenRoot(filepath.Dir(j.Local)); e != nil {
				return e
			}
			defer root.Close()
			localName = filepath.Base(j.Local)
		} else if localName, e = filepath.Rel(option.base, j.Local); e != nil || !filepath.IsLocal(localName) {
			return errors.New("目录下载路径越界")
		}
		part = filepath.Join(filepath.Dir(localName), "."+filepath.Base(localName)+".ssh-part-"+j.ID)
		if st, statErr := root.Lstat(localName); statErr == nil {
			// Recover a crash after no-clobber commit but before the final state
			// write. Only an already complete, hash-matching target is accepted.
			if !st.Mode().IsRegular() || st.Size() != j.Size || j.Hash == "" {
				return errors.New("本地目标已存在，不会覆盖")
			}
			f, err := root.Open(localName)
			if err != nil {
				return err
			}
			h := sha256.New()
			_, err = io.Copy(h, f)
			_ = f.Close()
			if err != nil {
				return err
			}
			if hex.EncodeToString(h.Sum(nil)) != j.Hash {
				return errors.New("本地目标已存在且内容不同，不会覆盖")
			}
			if partial, err := root.Lstat(part); err == nil && os.SameFile(st, partial) {
				_ = root.Remove(part)
			}
			return nil
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
		local, e = openPartial(root, part)
		if e != nil {
			return e
		}
		defer local.Close()
		defer local.Sync()
		st, e := local.Stat()
		if e != nil {
			return e
		}
		offset = st.Size()
		h := sha256.New()
		if _, e = io.Copy(h, local); e != nil {
			return e
		}
		prefix = hex.EncodeToString(h.Sum(nil))
	}
	kind := "put"
	if client.HasOwnerProof(owner) || j.Bytes > 0 {
		kind = "put-resume"
	}
	if j.Direction == "download" {
		kind = "get-resume"
	}
	op := approval.Operation{Host: j.Host, Endpoint: j.Endpoint, HostFingerprint: j.HostFingerprint, Kind: kind, Path: j.Remote, Client: label, TransferID: j.ID, Size: j.Size, Offset: offset, ContentHash: j.Hash, PrefixHash: prefix}
	if option.replacement != nil {
		kind = "replace"
		op.Kind, op.OriginalHash = kind, option.replacement.originalHash
		op.TransferID, op.Size = "", 0
	}
	var r approval.Request
	var ticket string
	if client.HasOwnerProof(owner) {
		r, ticket, e = m.client.RequestWithOwner(ctx, op, owner)
	} else {
		r, ticket, e = m.client.Request(ctx, op, 15*time.Minute)
	}
	// The owner's policy can refuse a resumed write outright, because SFTP cannot
	// prove an existing remote partial is not a hard link into a protected tree.
	// Re-uploading from the beginning is bounded and allowed, so ask for that
	// instead of leaving the job refused forever.
	if e == nil || !freshUploadFallback(kind, owner, j.Direction, e) {
		if e != nil {
			return e
		}
	} else {
		j.Bytes = 0
		kind = "put"
		op.Kind, op.Offset, op.PrefixHash = "put", 0, ""
		op.TransferID = vault.ShortID()
		if r, ticket, e = m.client.Request(ctx, op, 15*time.Minute); e != nil {
			return e
		}
	}
	if e = j.checkTarget(r.Operation); e != nil {
		return e
	}
	if j.Direction == "upload" {
		j.Endpoint, j.HostFingerprint = r.Operation.Endpoint, r.Operation.HostFingerprint
	}
	// ctx owns the private request connection. Cancelling it revokes authority
	// at the broker; a new connection with the old ticket cannot withdraw it.
	j.State = "waiting"
	j.RequestID = r.ID
	j.Error = ""
	if e = update(true); e != nil {
		return e
	}
	if client.HasOwnerProof(owner) {
		if e = m.client.DecideWithOwner(ctx, r.ID, true, false, owner); e != nil {
			return e
		}
	}
	if e = m.client.Wait(ctx, r.ID, ticket); e != nil {
		return e
	}
	stream, e := m.client.Start(ctx, r.ID, ticket, 0, 0)
	if e != nil {
		return e
	}
	defer stream.Close()
	j.Bytes = 0
	if kind != "replace" {
		if stream.Meta == nil {
			return errors.New("代理没有返回续传校验信息")
		}
		meta := *stream.Meta
		if meta.Offset < 0 || meta.Size < 0 || meta.Offset > meta.Size {
			return errors.New("代理返回的续传位置无效")
		}
		if j.Direction == "upload" {
			if meta.Size != j.Size || meta.Hash != j.Hash {
				return errors.New("上传元数据与批准内容不同")
			}
			h := sha256.New()
			if _, e = io.CopyN(h, local, meta.Offset); e != nil {
				return e
			}
			if hex.EncodeToString(h.Sum(nil)) != meta.PrefixHash {
				return errors.New("远程部分文件与本地前缀不匹配，请新建任务")
			}
		} else {
			if meta.Offset != offset || (j.Hash != "" && meta.Hash != j.Hash) {
				return errors.New("远程源文件在两次传输之间发生变化")
			}
			if j.ParentID != "" && meta.Size != j.Size {
				return errors.New("目录内源文件大小已变化，请新建下载任务")
			}
			// A first download has no hash yet: the broker computes it while
			// streaming and reports it with "done".
			if meta.Hash != "" {
				j.Hash = meta.Hash
			}
			j.Size = meta.Size
		}
		j.Bytes = meta.Offset
	}
	j.State = "running"
	if e = update(true); e != nil {
		return e
	}
	start := time.Now()
	base := j.Bytes
	lastSave := start
	progress := func(n int) {
		j.Bytes += int64(n)
		j.Speed = float64(j.Bytes-base) / max(time.Since(start).Seconds(), 0.001)
		flush := time.Since(lastSave) > time.Second
		if flush {
			lastSave = time.Now()
		}
		_ = update(flush)
	}
	if j.Direction == "upload" {
		buf := make([]byte, 48<<10)
		for {
			n, re := local.Read(buf)
			if n > 0 {
				if _, e = stream.Write(buf[:n]); e != nil {
					return e
				}
				progress(n)
			}
			if re == io.EOF {
				break
			}
			if re != nil {
				return re
			}
		}
		if e = stream.End(); e != nil {
			return e
		}
		var backup bytes.Buffer
		var output io.Writer = io.Discard
		if kind == "replace" {
			output = &backup
		}
		if _, _, e = stream.Copy(output, io.Discard); e != nil {
			return e
		}
		j.Backup = backup.String()
	} else {
		if _, e = local.Seek(offset, io.SeekStart); e != nil {
			return e
		}
		writer := countWriter{local, progress, j.Size - offset}
		if _, _, e = stream.Copy(&writer, io.Discard); e != nil {
			return e
		}
		if stream.Meta != nil && stream.Meta.Hash != "" {
			if j.Hash != "" && stream.Meta.Hash != j.Hash {
				return errors.New("远程源文件在传输时发生变化，部分文件已保留")
			}
			j.Hash = stream.Meta.Hash
		}
		if j.Bytes != j.Size {
			return io.ErrUnexpectedEOF
		}
		if j.Hash == "" {
			return errors.New("代理没有返回下载完整性校验值，部分文件已保留")
		}
		if e = local.Sync(); e != nil {
			return e
		}
		if _, e = local.Seek(0, io.SeekStart); e != nil {
			return e
		}
		h := sha256.New()
		if _, e = io.Copy(h, local); e != nil {
			return e
		}
		if hex.EncodeToString(h.Sum(nil)) != j.Hash {
			return errors.New("下载完整性校验失败，部分文件已保留")
		}
		if e = local.Close(); e != nil {
			return e
		}
		// Crash recovery after the commit below accepts the target only by hash.
		if e = update(true); e != nil {
			return e
		}
		if e = root.Link(part, localName); e != nil {
			return fmt.Errorf("本地无覆盖提交失败，部分文件保留: %w", e)
		}
		if e = root.Remove(part); e != nil {
			return e
		}
	}
	return nil
}

// openPartial creates or reopens a download partial inside root. A reopened
// partial must be the same private, single-link regular file that was checked
// before opening, so a swapped symlink or a hard link to another file is never
// appended to.
func openPartial(root *os.Root, name string) (*os.File, error) {
	before, e := root.Lstat(name)
	if os.IsNotExist(e) {
		return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	}
	if e != nil {
		return nil, e
	}
	if !safePartial(before) {
		return nil, errUnsafePartial
	}
	f, e := root.OpenFile(name, os.O_RDWR, 0)
	if e != nil {
		return nil, e
	}
	after, e := f.Stat()
	if e == nil && (!os.SameFile(before, after) || !safePartial(after)) {
		e = errUnsafePartial
	}
	if e == nil {
		e = checkPartialLinks(f, after)
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}

var errUnsafePartial = errors.New("本地部分文件类型或权限不安全")

func safePartial(st os.FileInfo) bool {
	return st.Mode().IsRegular() && (runtime.GOOS == "windows" || st.Mode().Perm()&0077 == 0)
}

type countWriter struct {
	w         io.Writer
	progress  func(int)
	remaining int64
}

func (w *countWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("下载超过批准的文件大小")
	}
	n, e := w.w.Write(p)
	w.remaining -= int64(n)
	w.progress(n)
	return n, e
}
