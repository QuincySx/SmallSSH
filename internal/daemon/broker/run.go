package broker

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"sshclient/internal/core/accesspolicy"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/operationrisk"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/sshconn"
	"sshclient/internal/model/fileattrs"
	"sshclient/internal/model/sshdata"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/protocol"
)

// runErrorMessage is the terminal frame a failed operation sends.
func runErrorMessage(e error) Message {
	msg := Message{Action: "error", Error: e.Error()}
	msg.ErrorCode = protocol.ErrorCodeFor(e)
	return msg
}

// run executes one ticketed operation on its own wire. The work has two
// halves with different owners: admitRun decides whether the operation may
// start (the authorization gate) and execution performs it (the engine).
func (s *Server) run(w *localipc.Wire, q Message, channel *callerChannel) {
	x := s.admitRun(w, q, channel)
	if x == nil {
		return
	}
	defer x.cancel()
	defer s.auth.approvals.Finish(q.ID)
	x.serve()
}

// execution is the state of one admitted operation: the approved request, the
// profile it resolved to, and the resources it has opened so far.
type execution struct {
	s       *Server
	w       *localipc.Wire
	q       Message
	channel *callerChannel
	ctx     context.Context
	cancel  context.CancelFunc
	op      approval.Operation
	r       approval.Request
	p       vault.Profile
	route   []vault.Profile
	scope   approval.GrantScope

	// unlockOwner releases the configuration and owner locks taken at
	// admission. It is called once the connection lease is taken.
	unlockOwner func()

	lease      poolLease
	recyclable bool
	reused     *sshconn.Client
	idle       time.Duration
	c          *sshconn.Client

	ended        bool
	failed       bool
	unlockWrites func()

	input       chan Message
	inputReady  atomic.Bool
	authWaiting atomic.Bool
	authResp    chan []string
	pumpStop    chan struct{}
	pumpDone    chan struct{}

	forward *sshconn.Forward
	shell   *sshconn.Shell
	up      *sshconn.UploadSession
	down    *sshconn.DownloadSession
	meta    *sshconn.TransferMeta
}

// admitRun is the authorization gate. It returns nil after answering the
// caller when the operation must not start. On success it still holds the
// configuration and owner locks so profile, policy and pool lease come from one
// configuration; execution.unlockOwner releases them.
func (s *Server) admitRun(w *localipc.Wire, q Message, channel *callerChannel) *execution {
	reject := func(e error) { _ = w.Send(runErrorMessage(e)) }
	s.store.mu.RLock()
	s.auth.mu.Lock()
	unlockOwner := func() {
		s.auth.mu.Unlock()
		s.store.mu.RUnlock()
	}
	if s.telemetry.auditFault.Load() {
		unlockOwner()
		reject(errAuditUnavailable)
		return nil
	}
	if !s.ownsRequest(channel, q.ID) {
		unlockOwner()
		reject(s.recordAuthorityFailure(approval.Operation{Kind: "run"}, q.ID, "invalid_authority", approval.ErrDenied, channel.peer))
		return nil
	}
	ctx, op, cancel, e := s.auth.approvals.Start(channel.ctx, q.ID, q.Ticket)
	if e != nil {
		unlockOwner()
		attempt := approval.Operation{Kind: "run", Client: q.Operation.Client}
		parent := ""
		if known, err := s.auth.approvals.Get(q.ID); err == nil {
			attempt.Host = known.Operation.Host
			parent = known.ParentID
		}
		reject(s.recordAuthorityFailure(attempt, parent, "invalid_authority", e, channel.peer))
		return nil
	}
	// The operation exists from here: every refusal must also end it.
	abort := func(e error) *execution {
		unlockOwner()
		reject(e)
		s.auth.approvals.Finish(q.ID)
		cancel()
		return nil
	}
	r, e := s.auth.approvals.Get(q.ID)
	if e != nil {
		return abort(e)
	}
	p, e := s.store.vault.Profile(op.Host)
	var route []vault.Profile
	if e == nil && op.Route.Temporary() && !r.OwnerIssued {
		e = approval.ErrDenied
	}
	if e == nil {
		route, e = s.operationRoute(p, op.Route)
		if e == nil {
			p = route[0]
		}
	}
	var scope approval.GrantScope
	if e == nil && r.ParentID != "" {
		parent, err := s.auth.approvals.Get(r.ParentID)
		if err != nil {
			e = err
		} else {
			scope = parent.Operation.Grant
		}
	}
	if e == nil && !r.OwnerIssued {
		e = s.checkAutomation(p, op, r.ParentID, r.Peer)
	}
	if e != nil {
		return abort(e)
	}
	if e = s.auditRequest("started", &r); e != nil {
		s.auth.approvals.Lock()
		return abort(e)
	}
	return &execution{s: s, w: w, q: q, channel: channel, ctx: ctx, cancel: cancel, op: op, r: r, p: p, route: route, scope: scope, unlockOwner: unlockOwner}
}

// serve connects, enforces the path policy and performs the operation. Its
// deferred cleanup runs in the reverse order of acquisition: resources, write
// lock, connection, the unfinished-operation record, then the input pump.
func (x *execution) serve() {
	defer x.stopInput()
	defer x.auditUnfinished()
	// Read from the instant execution starts, including while SSH is still
	// dialing/handshaking. EOF must cancel that work before a ready frame exists.
	stop := context.AfterFunc(x.ctx, func() { x.w.Close() })
	defer stop()
	x.startInput()
	x.leaseConnection()
	connectCtx := x.ctx
	if x.r.OwnerIssued {
		connectCtx = sshconn.WithKeyboardInteractive(connectCtx, func(ctx context.Context, ch sshdata.AuthChallenge) ([]string, error) {
			x.authWaiting.Store(true)
			defer x.authWaiting.Store(false)
			if err := x.w.Send(Message{Action: "auth-challenge", AuthChallenge: &ch}); err != nil {
				return nil, err
			}
			select {
			case answers, ok := <-x.authResp:
				if !ok {
					return nil, context.Canceled
				}
				return answers, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
	}
	c, e := x.s.connect(connectCtx, x.route, x.reused, x.idle)
	if e != nil {
		x.fail(e)
		return
	}
	x.c = c
	defer x.releaseConnection()
	defer x.releaseWrites()
	if e = x.enforcePolicy(); e != nil {
		x.fail(e)
		return
	}
	defer x.closeResources()
	if e = x.openResources(); e != nil {
		x.fail(e)
		return
	}
	x.inputReady.Store(true)
	if e = x.w.Send(Message{Action: "ready", Transfer: x.meta, ListenAddress: x.listenAddress()}); e != nil {
		return
	}
	x.dispatch()
}

func (x *execution) dispatch() {
	switch x.op.Kind {
	case "tunnel":
		x.serveTunnel()
	case "docker-logs", "compose-plan", "compose-update":
		if err := x.s.runDockerWork(x.ctx, x.c, x.w, x.op, x.lockWrites, x.finish); err != nil {
			x.fail(err)
		}
	case "file-info", "file-attributes":
		x.serveFileInfo()
	case "mkdir", "rename", "remove", "chmod":
		x.serveMutate()
	case "monitor":
		if x.p.IsFTP() {
			x.fail(errors.New("FTP/FTPS 连接仅支持文件管理，不支持服务器状态监控"))
			return
		}
		if e := x.s.streamSharedMonitor(x.ctx, x.c, x.p.ID, x.p.Fingerprint, x.w, x.lease); e != nil && x.ctx.Err() == nil {
			x.fail(e)
		}
	case "exec", "upgrade-preview":
		x.serveExec()
	case "list":
		x.serveList()
	case "get-resume":
		x.serveGetResume()
	case "get":
		x.serveGet()
	case "put", "replace", "put-resume":
		x.servePut()
	case "shell", "docker-terminal":
		x.serveShell()
	}
}

// finish writes the terminal frame after recording the outcome. It succeeds
// at most once so a failure after "done" cannot rewrite the audit record.
func (x *execution) finish(result Message) error {
	if x.ended {
		return errors.New("操作已结束")
	}
	x.ended = true
	outcome := "success"
	if result.Action == "error" || result.ExitCode != 0 {
		outcome = "failed"
	}
	if x.ctx.Err() != nil {
		outcome = "cancelled"
	}
	var code *int
	if result.Action == "done" {
		code = &result.ExitCode
	}
	if err := x.s.auditCompletion(&x.r, outcome, code); err != nil {
		return err
	}
	return x.w.Send(result)
}

func (x *execution) fail(err error) {
	x.failed = true
	_ = x.finish(runErrorMessage(err))
}

// auditUnfinished records an operation that ended without a terminal frame.
func (x *execution) auditUnfinished() {
	if x.ended {
		return
	}
	outcome := "unknown"
	if x.ctx.Err() != nil {
		outcome = "cancelled"
	}
	_ = x.s.auditCompletion(&x.r, outcome, nil)
}

// startInput reads the wire for the whole operation. Only streaming kinds may
// send frames, and only after the ready frame; anything else cancels.
func (x *execution) startInput() {
	x.input = make(chan Message, 1)
	x.authResp = make(chan []string, 1)
	x.pumpStop = make(chan struct{})
	x.pumpDone = make(chan struct{})
	kind := x.op.Kind
	streamInput := kind == "shell" || kind == "docker-terminal" || kind == "put" || kind == "replace" || kind == "put-resume"
	go func() {
		defer close(x.pumpDone)
		defer close(x.input)
		defer close(x.authResp)
		for {
			var message Message
			if err := x.w.Receive(&message); err != nil {
				x.cancel()
				return
			}
			if message.Action == "auth-response" && x.authWaiting.Load() {
				select {
				case x.authResp <- message.AuthAnswers:
				case <-x.ctx.Done():
					return
				case <-x.pumpStop:
					return
				}
				continue
			}
			endTunnel := kind == "tunnel" && message.Action == "end"
			if (!streamInput && !endTunnel) || !x.inputReady.Load() {
				x.cancel()
				return
			}
			select {
			case x.input <- message:
			case <-x.ctx.Done():
				return
			case <-x.pumpStop:
				return
			}
		}
	}()
}

// stopInput runs after the outcome record and the pool return, so it cannot
// change the cancellation state they read.
func (x *execution) stopInput() {
	if x.pumpDone != nil {
		close(x.pumpStop)
		x.w.Close()
		<-x.pumpDone
	}
}

func (x *execution) receive(message *Message) error {
	if err := x.ctx.Err(); err != nil {
		return err
	}
	select {
	case value, ok := <-x.input:
		if !ok {
			return io.EOF
		}
		*message = value
		return nil
	case <-x.ctx.Done():
		return x.ctx.Err()
	}
}

// leaseConnection snapshots the configuration while the owner lock still
// protects the profile, then releases that lock. A short operation reuses the
// connection the previous one left behind. A terminal or a stream keeps its
// own, bound to its own context: revoking it must still end the transport it
// opened.
func (x *execution) leaseConnection() {
	key := pooledKey(x.p)
	// A runtime source captures its own upstream route. Even if two sources
	// have the same relay host, their authenticated transports cannot mix.
	key.options += "\x00" + x.op.Route.Key()
	// Both transport reuse and canonical path caches retain this exact
	// configuration identity.
	x.lease = x.s.engine.conns.lease(key)
	x.recyclable = pooledKinds[x.op.Kind]
	if x.recyclable {
		x.reused, x.idle = x.s.engine.conns.takeIdle(x.ctx, x.lease)
	}
	x.unlockOwner()
}

// releaseConnection hands the connection on only after a clean operation: a
// failed one may leave its channel wedged.
func (x *execution) releaseConnection() {
	if x.recyclable && !x.failed && x.ctx.Err() == nil {
		x.s.engine.conns.put(x.lease, x.c)
		return
	}
	x.c.Close()
}

func (x *execution) lockWrites() error {
	if x.unlockWrites != nil {
		return nil
	}
	release, err := x.s.engine.writes.acquire(x.ctx, hostWriteKey(x.p))
	if err != nil {
		return err
	}
	x.unlockWrites = release
	return nil
}

func (x *execution) releaseWrites() {
	if x.unlockWrites != nil {
		x.unlockWrites()
	}
}

// enforcePolicy applies the protected-root policy and the delegated grant
// scope. A refusal is audited and returned for the caller to report.
func (x *execution) enforcePolicy() error {
	s, op, r, p, c, ctx := x.s, x.op, x.r, x.p, x.c, x.ctx
	if !r.OwnerIssued && !p.Policy.Unrestricted {
		roots := p.Policy.Paths()
		// Resolving the protected roots is the expensive part and they are the
		// owner's configuration, so the canonical form is cached briefly. The
		// path being changed is still resolved on every operation.
		var canonical []string
		if len(accesspolicy.MutationPaths(op)) > 0 || len(accesspolicy.ReadPaths(op)) > 0 {
			key := rootCacheKey(x.lease, roots)
			cached, ok := s.engine.roots.get(key)
			if !ok {
				var err error
				if cached, err = c.ResolveProtectedRoots(ctx, roots); err != nil {
					return s.recordRefusal(op, r.ParentID, "protected_path", p.Name, err, r.Peer)
				}
				s.engine.roots.put(key, cached)
			}
			canonical = cached
		}
		if paths := accesspolicy.MutationPaths(op); len(paths) > 0 {
			// Hold the same lock from remote path inspection through commit;
			// another operation on this server cannot swap a checked ancestor.
			if err := x.lockWrites(); err != nil {
				return err
			}
			if err := c.CheckProtectedPathsCanonical(ctx, paths, roots, canonical); err != nil {
				return s.recordRefusal(op, r.ParentID, "protected_path", p.Name, err, r.Peer)
			}
		}
		if paths := accesspolicy.ReadPaths(op); len(paths) > 0 {
			if err := x.lockWrites(); err != nil {
				return err
			}
			if err := c.CheckProtectedReadPathsCanonical(ctx, paths, roots, canonical); err != nil {
				return s.recordRefusal(op, r.ParentID, "protected_path", p.Name, err, r.Peer)
			}
		}
	}
	writeRoot := x.scope.WriteRoot
	if r.ParentGeneration != "" && !r.MediumReview && writeRoot == "" && operationrisk.ReviewOptionalMutation(op.Kind, op.Path, op.Destination) {
		writeRoot = "/"
	}
	if x.scope.ReadRoot != "" || writeRoot != "" {
		readPaths, mutationPaths := accesspolicy.ReadPaths(op), accesspolicy.MutationPaths(op)
		if len(readPaths) > 0 || len(mutationPaths) > 0 {
			if err := x.lockWrites(); err != nil {
				return err
			}
		}
		err := c.CheckAllowedPaths(ctx, readPaths, x.scope.ReadRoot)
		if err == nil {
			err = c.CheckAllowedPaths(ctx, mutationPaths, writeRoot)
		}
		if err != nil {
			return s.recordRefusal(op, r.ParentID, "scope_denied", p.Name, err, r.Peer)
		}
	}
	return nil
}

// openResources opens what the operation kind needs before the ready frame:
// a port forward, a shell, or a prepared upload/download.
func (x *execution) openResources() error {
	op, c, ctx := x.op, x.c, x.ctx
	if op.Kind == "tunnel" {
		forward, err := c.Forward(ctx, op.Tunnel)
		if err != nil {
			return err
		}
		x.forward = forward
		if op.Tunnel.Kind == "socks5" {
			x.s.engine.liveForwards.Store(x.q.ID, forward.Address())
		}
	}
	if op.Kind == "shell" || op.Kind == "docker-terminal" {
		command := ""
		if op.Kind == "docker-terminal" {
			var err error
			if command, err = op.Docker.Command(op.Kind); err != nil {
				return err
			}
		}
		shell, err := c.ShellCommand(ctx, x.q.Cols, x.q.Rows, command)
		if err != nil {
			return err
		}
		x.shell = shell
	}
	if op.Kind == "put-resume" || op.Kind == "put" && op.TransferID != "" {
		if err := x.lockWrites(); err != nil {
			return err
		}
		var (
			up  *sshconn.UploadSession
			err error
		)
		if op.Kind == "put" {
			up, err = c.PrepareNewUpload(ctx, op.Path, op.TransferID, op.ContentHash, op.Size)
		} else {
			up, err = c.PrepareUpload(ctx, op.Path, op.TransferID, op.ContentHash, op.Size)
		}
		if err != nil {
			return err
		}
		x.up = up
		x.meta = &up.Meta
	}
	if op.Kind == "get-resume" {
		// A frontend from before the version header reads the hash only from
		// the first reply.
		down, err := c.PrepareDownload(ctx, op.Path, op.Offset, op.PrefixHash, op.ContentHash, x.q.Version == 0)
		if err != nil {
			return err
		}
		x.down = down
		x.meta = &down.Meta
	}
	return nil
}

func (x *execution) closeResources() {
	if x.forward != nil {
		x.forward.Close()
		if x.op.Tunnel.Kind == "socks5" {
			x.s.engine.liveForwards.Delete(x.q.ID)
		}
	}
	if x.shell != nil {
		x.shell.Close()
	}
	if x.up != nil {
		x.up.Close()
	}
	if x.down != nil {
		x.down.Close()
	}
}

func (x *execution) listenAddress() string {
	if x.forward != nil {
		return x.forward.Address()
	}
	return ""
}

func (x *execution) serveTunnel() {
	select {
	case <-x.forward.Done():
		if e := x.forward.Wait(); e != nil && x.ctx.Err() == nil {
			x.fail(e)
			return
		}
	case _, ok := <-x.input:
		// Only an explicit end on this tunnel's own ready stream gets
		// an acknowledgement. EOF and revocation still cancel promptly.
		if !ok || x.ctx.Err() != nil {
			return
		}
		x.closeResources()
		x.forward = nil
	}
	_ = x.finish(Message{Action: "done"})
}

func (x *execution) serveFileInfo() {
	var info fileattrs.Info
	var err error
	if x.op.Kind == "file-info" {
		if x.r.OwnerIssued {
			info, err = x.c.FileInfo(x.ctx, x.op.Path)
		} else {
			info, err = x.c.FileInfoBasic(x.ctx, x.op.Path)
		}
	} else if err = x.lockWrites(); err == nil {
		info, err = x.c.SetFileAttributes(x.ctx, x.op.Path, x.op.Attributes)
	}
	if info.Valid {
		if e := x.w.Send(Message{Action: "file-info", FileInfo: &info}); e != nil {
			return
		}
	}
	if err != nil {
		x.fail(err)
		return
	}
	_ = x.finish(Message{Action: "done"})
}

func (x *execution) serveMutate() {
	e := x.lockWrites()
	if e == nil {
		e = x.c.Mutate(x.ctx, x.op.Kind, x.op.Path, x.op.Destination, x.op.Mode)
	}
	if e != nil {
		x.fail(e)
		return
	}
	_ = x.finish(Message{Action: "done"})
}

func (x *execution) serveExec() {
	command := x.op.Command
	if x.op.Kind == "upgrade-preview" {
		// Use only the existing package indexes and a fixed simulation. No
		// package, options, or configuration can be supplied by the caller.
		command = "LC_ALL=C /usr/bin/apt-get --simulate --no-download upgrade"
	}
	result, e := x.c.Exec(x.ctx, command)
	if e != nil {
		x.fail(e)
		return
	}
	if _, e = (dataWriter{x.w, "stdout"}).Write([]byte(result.Stdout)); e != nil {
		return
	}
	if _, e = (dataWriter{x.w, "stderr"}).Write([]byte(result.Stderr)); e != nil {
		return
	}
	_ = x.finish(Message{Action: "done", ExitCode: result.ExitCode})
}

func (x *execution) serveList() {
	files, e := x.c.List(x.ctx, x.op.Path)
	if e != nil {
		x.fail(e)
		return
	}
	// Bound response frames even for large directories.
	for len(files) > 0 {
		n := min(len(files), 128)
		if e = x.w.Send(Message{Action: "files", Files: files[:n]}); e != nil {
			return
		}
		files = files[n:]
	}
	_ = x.finish(Message{Action: "done"})
}

func (x *execution) serveGetResume() {
	if e := x.down.Copy(dataWriter{x.w, "data"}); e != nil {
		x.fail(e)
		return
	}
	_ = x.finish(Message{Action: "done", Transfer: &x.down.Meta})
}

func (x *execution) serveGet() {
	if e := x.c.Download(x.ctx, x.op.Path, dataWriter{x.w, "data"}); e != nil {
		x.fail(e)
		return
	}
	_ = x.finish(Message{Action: "done"})
}

func (x *execution) servePut() {
	if e := x.lockWrites(); e != nil {
		x.fail(e)
		return
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	go func() {
		for {
			var m Message
			if e := x.receive(&m); e != nil {
				writer.CloseWithError(e)
				x.cancel()
				return
			}
			switch m.Action {
			case "data":
				if _, e := writer.Write(m.Data); e != nil {
					return
				}
			case "end":
				writer.Close()
				return
			default:
				writer.CloseWithError(errors.New("上传消息格式错误"))
				return
			}
		}
	}()
	var e error
	if x.up != nil {
		e = x.up.Finish(reader)
	} else if x.op.Kind == "replace" {
		var backup string
		backup, e = x.c.Replace(x.ctx, x.op.Path, reader, x.op.ContentHash, x.op.OriginalHash)
		if e == nil {
			_, e = (dataWriter{x.w, "stdout"}).Write([]byte(backup))
		}
	} else {
		e = x.c.Upload(x.ctx, x.op.Path, reader, x.op.ContentHash)
	}
	if e != nil {
		x.fail(e)
		return
	}
	_ = x.finish(Message{Action: "done"})
}

// startStatusMonitor shares the server-status collector with a terminal. It
// returns the stop function and the toggle for whether the status is still on
// screen: without that the collector would keep probing a server nobody is
// looking at.
func (x *execution) startStatusMonitor() (finish func(), setActive func(bool)) {
	statusCtx, stopStatus := context.WithCancel(x.ctx)
	statusDone := make(chan struct{})
	var statusMu sync.Mutex
	var statusCollector *monitorCollector
	var statusSub *monitorSubscription
	ready := make(chan struct{})
	var markReady sync.Once
	go func() {
		defer close(statusDone)
		_ = x.s.streamSharedMonitorWith(statusCtx, x.c, x.p.ID, x.p.Fingerprint, x.w, func(coll *monitorCollector, sub *monitorSubscription) {
			statusMu.Lock()
			statusCollector, statusSub = coll, sub
			statusMu.Unlock()
			markReady.Do(func() { close(ready) })
		}, x.lease)
		// A subscription that failed before registering must not leave the
		// reader below waiting on it.
		markReady.Do(func() { close(ready) })
	}()
	finish = sync.OnceFunc(func() {
		stopStatus()
		// Closing the transport also releases any blocked SSH channel opens.
		x.c.Close()
		<-statusDone
	})
	setActive = func(active bool) {
		<-ready
		statusMu.Lock()
		coll, sub := statusCollector, statusSub
		statusMu.Unlock()
		x.s.activateMonitor(coll, sub, active)
	}
	return finish, setActive
}

func (x *execution) serveShell() {
	finishStatus := func() {}
	setStatusActive := func(bool) {}
	if x.op.ServerStatus {
		finishStatus, setStatusActive = x.startStatusMonitor()
		defer finishStatus()
	}
	go func() {
		defer x.cancel()
		for {
			var m Message
			if x.receive(&m) != nil {
				return
			}
			switch m.Action {
			case "data":
				if _, e := x.shell.Write(m.Data); e != nil {
					return
				}
			case "resize":
				if x.shell.Resize(m.Cols, m.Rows) != nil {
					return
				}
			case "monitor":
				setStatusActive(m.MonitorActive)
			default:
				return
			}
		}
	}()
	if _, e := io.Copy(dataWriter{x.w, "data"}, x.shell); e != nil && x.ctx.Err() == nil {
		x.fail(e)
		return
	}
	finishStatus()
	_ = x.finish(Message{Action: "done"})
}
