// Package broker is the sole SSH authority for both desktop and AI clients.
package broker

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/ownercap"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/sshconn"
	"sshclient/internal/daemon/system1judge"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/protocol"
)

// Message preserves the existing broker-facing name for the shared contract.
type Message = protocol.Message

// Server is the sole SSH authority. Its state is grouped by who owns it, each
// group guarding itself:
//
//   - store (WorkspaceStore): the unlocked vault and the lock that serializes
//     saved-configuration writes against snapshots.
//   - auth (AuthGate): approvals, owner sessions, caller channels and the
//     request bindings that decide who may start an operation.
//   - engine (ExecutionEngine): the pooled connections, per-host write locks and
//     path caches that running operations share.
//   - telemetry (TelemetryHub): the audit log and the shared monitor collectors.
//
// Lock order is store.mu, then auth.mu; neither is held while waiting on the
// network.
type Server struct {
	store     workspaceStore
	auth      authGate
	engine    executionEngine
	telemetry telemetryHub

	listener     net.Listener
	ctx          context.Context
	cancel       context.CancelFunc
	release      func()
	once         sync.Once
	wg           sync.WaitGroup
	errMu        sync.Mutex
	err          error
	slots        chan struct{}
	dir          string
	tlsConfig    *tls.Config
	publicKeyPin string

	identityMu    sync.Mutex
	identityAgent identityController

	// system1 is the optional local GGUF judge (nil unless explicitly enabled).
	system1 *system1judge.Adapter
}

// workspaceStore owns the decrypted vault. mu serializes saved-config writes
// against the snapshots that profile, policy and pool lease are read from.
type workspaceStore struct {
	vault *vault.Session
	mu    sync.RWMutex
}

// authGate holds who may do what: the approval manager plus the owner-session
// and caller-channel bookkeeping. mu is taken after workspaceStore.mu and never
// under it.
type authGate struct {
	approvals       *approval.Manager
	mu              sync.Mutex
	challenges      map[string]time.Time
	registry        *ownercap.Registry
	leases          map[string]*OwnerLease
	channels        map[string]*callerChannel
	requestChannels map[string]*callerChannel
	requestOwners   map[string]string
}

// executionEngine holds what concurrently running operations share.
type executionEngine struct {
	writes       hostWriteLocks
	conns        connPool
	roots        protectedRootCache
	liveForwards sync.Map
}

// telemetryHub holds the audit log and the shared monitor collectors.
type telemetryHub struct {
	audit      *audit
	auditFault atomic.Bool
	monitor    monitorHub
	sealOnce   sync.Once
	sealErr    error
}

// OwnerVault is the unlocked vault session the owner frontend that opened this
// Server uses to sign its own requests. It is not a way to reach the vault from
// an AI or remote caller: those only ever see the protocol.
func (s *Server) OwnerVault() *vault.Session { return s.store.vault }

// ApprovalManager exposes the approval state to in-process owner frontends and
// tests that inspect request status. Decisions still go through the protocol.
func (s *Server) ApprovalManager() *approval.Manager { return s.auth.approvals }

// Open takes exclusive ownership of the vault until Close. The caller reads the
// password from its human-facing UI/TTY, never an AI RPC or command argument.
func Open(dir string, pass []byte) (*Server, error) {
	v, e := vault.Read(filepath.Join(dir, "vault.json"), pass)
	if e != nil {
		return nil, e
	}
	return OpenSession(dir, v)
}

// OpenSession takes ownership, including on failure. Only local owner frontends
// obtain this decrypted session through a master password or system verification.
func OpenSession(dir string, v *vault.Session) (*Server, error) {
	return openSession(dir, v, time.Now)
}

func openSession(dir string, v *vault.Session, now func() time.Time) (*Server, error) {
	return openSessionWithOwnerRegistry(dir, v, now, "", false)
}

// OpenManagedSession is the authenticated host entry point. It has the same
// vault ownership and failure cleanup as OpenSession and additionally creates
// the in-memory owner-session registry for this Server. The epoch comes from
// the trusted local host; the legacy constructor never enables management.
func OpenManagedSession(dir string, owner *vault.Session, epoch string) (*Server, error) {
	return openSessionWithOwnerRegistry(dir, owner, time.Now, epoch, true)
}

func openSessionWithOwnerRegistry(dir string, v *vault.Session, now func() time.Time, epoch string, managed bool) (*Server, error) {
	if v == nil {
		return nil, errors.New("保险库会话为空")
	}
	release, e := localipc.Acquire(dir)
	if e != nil {
		v.Close()
		return nil, e
	}
	return openSessionWithRelease(dir, v, now, epoch, managed, release)
}

func openSessionWithRelease(dir string, v *vault.Session, now func() time.Time, epoch string, managed bool, release func()) (*Server, error) {
	l, e := localipc.Listen(dir)
	if e != nil {
		v.Close()
		release()
		return nil, e
	}
	log, e := openAudit(dir)
	if e != nil {
		l.Close()
		v.Close()
		release()
		return nil, e
	}
	// A log rewritten as a whole is internally consistent. The head the vault
	// stored is what makes that visible: the retained history must still contain
	// that record. Everything after it is a tail nobody committed — a crash, or a
	// lock that could not seal the vault — so it is not a rewrite. Losing the
	// anchored record is, and that stops the app here.
	if want := v.AuditHead(); want != "" {
		if got := log.head(); got != want {
			found, err := log.contains(want)
			if err != nil || !found {
				log.close()
				l.Close()
				v.Close()
				release()
				if err != nil {
					return nil, err
				}
				return nil, errors.New("审计历史的锚点已不存在：记录可能被整体重写或截断，请从备份恢复审计历史后再解锁")
			}
		}
	}
	// Keep the committed anchor inside retention even when this unlocked core
	// survives several rotations and later exits without a clean close.
	log.store.SetRotationCheckpoint(func(head string) error {
		return v.SaveAuditHead(VaultPath(dir), head)
	})
	if e = log.write("unlocked", nil); e != nil {
		log.close()
		l.Close()
		v.Close()
		release()
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	identity, err := v.BrokerIdentity()
	var tlsConfig *tls.Config
	var publicKeyPin string
	if err == nil {
		tlsConfig, publicKeyPin, err = localipc.ServerTLS(identity)
		clear(identity)
	}
	if err != nil {
		cancel()
		l.Close()
		log.close()
		v.Close()
		release()
		return nil, err
	}
	s := &Server{
		store:        workspaceStore{vault: v},
		auth:         authGate{approvals: approval.NewWithClock(v.Proof, now), challenges: make(map[string]time.Time), channels: make(map[string]*callerChannel), requestChannels: make(map[string]*callerChannel), requestOwners: make(map[string]string)},
		telemetry:    telemetryHub{audit: log},
		listener:     l,
		ctx:          ctx,
		cancel:       cancel,
		release:      release,
		slots:        make(chan struct{}, 64),
		dir:          dir,
		tlsConfig:    tlsConfig,
		publicKeyPin: publicKeyPin,
	}
	if managed {
		registry, err := ownercap.NewRegistry(epoch, func(id string) { s.ownerSessionRevoked(id) })
		if err != nil {
			cancel()
			l.Close()
			log.close()
			localipc.DestroyServerTLS(tlsConfig)
			v.Close()
			release()
			return nil, err
		}
		s.auth.registry = registry
		s.auth.leases = make(map[string]*OwnerLease)
	}
	// Only an authenticated owner session can publish initial trust. Existing
	// different anchors remain untouched and require explicit owner repair.
	_ = localipc.PairBroker(dir, publicKeyPin, false)
	if adapter, err := system1judge.MountIfEnabled(s, system1judge.ConfigFromEnv(), system1judge.Options{}); err != nil {
		// Misconfigured enable must not brick unlock; leave judge unset (fail closed to rules).
		_ = err
	} else {
		s.system1 = adapter
	}
	s.startPackagedIdentityAgent()
	s.wg.Add(2)
	go s.serve()
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.checkChannels()
				if s.auth.registry != nil {
					s.auth.registry.Sweep()
				}
				s.auth.approvals.Sweep()
				s.auditExpiries()
				// A pooled connection whose profile is never used again has no
				// other chance to expire.
				s.engine.conns.sweep()
				s.engine.roots.sweep()
				s.telemetry.monitor.sweepBudgets(time.Now())
			}
		}
	}()
	return s, nil
}

func (s *Server) serve() {
	defer s.wg.Done()
	for {
		c, e := s.listener.Accept()
		if e != nil {
			if s.ctx.Err() == nil {
				s.recordFault(fmt.Errorf("代理核心接受连接: %w", e))
				go s.Close()
			}
			return
		}
		select {
		case s.slots <- struct{}{}:
			s.wg.Add(1)
			go func() { defer s.wg.Done(); defer func() { <-s.slots }(); s.handle(c) }()
		default:
			c.Close()
		}
	}
}

var closedServerDone = func() <-chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}()

// Done reports when this authority has stopped accepting new work. Close is
// still the barrier for complete resource cleanup.
func (s *Server) Done() <-chan struct{} {
	if s == nil || s.ctx == nil {
		return closedServerDone
	}
	return s.ctx.Done()
}

// Err returns the first fatal serving error, if any. A normal Close is not a
// fault.
func (s *Server) Err() error {
	if s == nil {
		return nil
	}
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

func (s *Server) recordFault(err error) {
	if s == nil || err == nil {
		return
	}
	s.errMu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.errMu.Unlock()
}

func (s *Server) Close() {
	s.once.Do(func() {
		s.engine.roots.clear()
		s.cancel()
		s.closeIdentityAgent()
		if s.system1 != nil {
			s.system1.Close()
			s.system1 = nil
		}
		s.listener.Close()
		if s.auth.registry != nil {
			s.auth.registry.Close()
		}
		s.auth.approvals.Lock()
		s.telemetry.monitor.close()
		s.wg.Wait()
		localipc.DestroyServerTLS(s.tlsConfig)
		s.telemetry.monitor.wg.Wait()
		_ = s.SealAudit()
		s.engine.conns.clear()
		s.telemetry.audit.close()
		s.store.vault.Close()
		s.release()
	})
}

// SealAudit writes the closing record and stores its head in the vault. The
// desktop calls it while the vault can still be sealed — the signing key is
// dropped right after, and a sealed vault cannot be written again, which would
// leave the anchor behind the history it was meant to commit. Close calls it
// too, and the two cannot both run, so a lock followed by a quit writes one
// closing record and one anchor.
func (s *Server) SealAudit() error {
	s.telemetry.sealOnce.Do(func() {
		if s.telemetry.audit == nil || s.store.vault == nil {
			return
		}
		s.auditExpiries()
		_ = s.auditRequest("locked", nil)
		s.telemetry.sealErr = s.telemetry.audit.store.Checkpoint()
	})
	return s.telemetry.sealErr
}
func (s *Server) handleMessage(w *localipc.Wire, q Message, channel *callerChannel) error {
	if q.Action == "run" {
		w.Conn.SetReadDeadline(time.Time{})
		s.run(w, q, channel)
		return nil
	}
	var response Message
	var err error
	if q.Action == "probeHost" || q.Action == "measureRoutes" {
		response, err = s.probeHost(w, q, channel)
	} else {
		response, err = s.controlMessage(q, channel)
	}
	if err != nil {
		response = errorResponse(err)
	}
	return w.Send(response)
}

// The unauthenticated SSH probe needs the wire only to observe disconnects.
// Authorization state transitions use the transport-free controlMessage path.
func (s *Server) probeHost(w *localipc.Wire, q Message, channel *callerChannel) (result Message, resultErr error) {
	if !s.ownerQuery(q, channel) {
		return Message{}, s.ownerRequiredFailure(q, channel)
	}
	ctx, cancel := context.WithTimeout(channel.ctx, 8*time.Second)
	// A disconnect cancels the unauthenticated probe too. The handler loop is
	// the wire's only reader, so the watch only peeks at the socket, and it
	// has stopped before the next message is read.
	watching := make(chan struct{})
	go func() { defer close(watching); localipc.WatchDisconnect(ctx, channel.conn, cancel) }()
	defer func() { cancel(); <-watching }()
	var algorithm string
	proto := q.Protocol
	network := connectcfg.Network{}
	if q.Network != nil {
		network = *q.Network
	}
	if q.ID != "" {
		if saved, err := s.store.vault.Profile(q.ID); err == nil {
			if proto == "" {
				proto = saved.Protocol
			}
			if saved.Host == q.Target && saved.Port == q.Port && saved.Fingerprint == q.ExpectedFingerprint {
				algorithm = saved.HostKeyAlgorithm
			}
			if q.Network == nil {
				network = saved.Network
			}
			if q.KeepProxyCredential && network.Proxy.Public() == saved.Network.Proxy.Public() {
				network.Proxy.Password = saved.Network.Proxy.Password
			}
		}
	}
	var route []vault.Profile
	var e error
	if q.ConnectionRoute != nil {
		if q.Network != nil {
			return Message{}, errors.New("连接线路不能与手填代理同时使用")
		}
		target, err := s.store.vault.Profile(q.ID)
		if err != nil {
			return Message{}, err
		}
		route, e = s.operationRoute(target, *q.ConnectionRoute)
	} else {
		route, e = s.store.vault.ResolveRoute(vault.Profile{ID: q.ID, Network: network})
	}

	if e != nil {
		return Message{}, e
	}
	if len(route) > 1 {
		// The relay authenticates even though the destination probe does not.
		request := approval.Request{ID: vault.ShortID(), Nonce: vault.ShortID(), OwnerIssued: true, Status: "running", Expires: time.Now().Add(8 * time.Second), Operation: approval.Operation{Kind: "route-probe", Host: q.ID, Client: "所有者连接探测", Endpoint: net.JoinHostPort(q.Target, strconv.Itoa(q.Port)), HostFingerprint: q.ExpectedFingerprint, Destination: route[0].Network.Relay}}
		if e := s.auditRequest("started", &request); e != nil {
			return Message{}, e
		}
		defer func() {
			outcome := "success"
			if resultErr != nil {
				outcome = "failed"
			}
			if ctx.Err() != nil {
				outcome = "cancelled"
			}
			if len(result.RouteMeasurements) > 0 {
				available := false
				for _, measurement := range result.RouteMeasurements {
					available = available || measurement.Available
				}
				if !available {
					outcome = "failed"
				}
			}
			if e := s.auditCompletion(&request, outcome, nil); e != nil {
				result, resultErr = Message{}, e
			}
		}()
	}
	if q.Action == "measureRoutes" {
		if q.ExpectedFingerprint == "" {
			return Message{}, errors.New("请先保存并核对目标主机指纹")
		}
		route[0].HostKeyAlgorithm = algorithm
		route[0].Host, route[0].Port, route[0].Fingerprint = q.Target, q.Port, q.ExpectedFingerprint
		measured, e := sshconn.MeasureRoutes(ctx, route)
		return Message{RouteMeasurements: measured}, e
	}
	identity, e := sshconn.ProbeRouteForProtocol(ctx, proto, q.Target, q.Port, route[0].Network, route[1:])
	if e != nil {
		return Message{}, e
	}
	return Message{HostIdentity: &identity}, nil
}

type dataWriter struct {
	w      *localipc.Wire
	action string
}

func (d dataWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		size := min(len(p), 48<<10)
		if e := d.w.Send(Message{Action: d.action, Data: p[:size]}); e != nil {
			return n, e
		}
		n += size
		p = p[size:]
	}
	return n, nil
}

func VaultPath(dir string) string { return filepath.Join(dir, "vault.json") }
func Exists(dir string) bool      { _, e := os.Stat(VaultPath(dir)); return e == nil }

func ProfileProof(challenge string, p vault.Profile, prove func([]byte) ([]byte, error)) ([]byte, error) {
	return protocol.ProfileProof(challenge, p, prove)
}

func ProfileChangeProof(challenge string, p vault.ProfileChange, prove func([]byte) ([]byte, error)) ([]byte, error) {
	return protocol.ProfileChangeProof(challenge, p, prove)
}

func OwnerRequestProof(challenge string, op approval.Operation, prove func([]byte) ([]byte, error)) ([]byte, error) {
	return protocol.OwnerRequestProof(challenge, op, prove)
}
