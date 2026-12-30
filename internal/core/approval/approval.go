// Package approval implements immutable operations and expiring, one-use requests. A caller
// cannot approve its own request without an owner proof derived from the vault.
// Renewable sessions retain their ID but require a fresh signed nonce generation.
package approval

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sshclient/internal/core/operationrisk"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/fileattrs"
	"sshclient/internal/model/serverops"
	"sync"
	"time"
)

var ErrDenied = errors.New("请求未获批准、已到期或已撤销")
var ErrReviewPending = errors.New("相同操作正在等待确认，请等待原请求；不会重复执行")

type Operation struct {
	Route           connectcfg.RouteSelection `json:"route,omitzero"`
	Tunnel          connectcfg.Tunnel         `json:"tunnel,omitzero"`
	Docker          serverops.DockerRequest   `json:"docker,omitzero"`
	Compose         serverops.ComposeRequest  `json:"compose,omitzero"`
	Attributes      fileattrs.Change          `json:"attributes,omitzero"`
	UnlockIntent    string                    `json:"unlockIntent,omitempty"`
	Grant           GrantScope                `json:"grant,omitzero"`
	ServerStatus    bool                      `json:"serverStatus,omitempty"`
	TransferID      string                    `json:"transferId,omitempty"`
	Size            int64                     `json:"size,omitempty"`
	Offset          int64                     `json:"offset,omitempty"`
	PrefixHash      string                    `json:"prefixHash,omitempty"`
	Host            string                    `json:"host"`
	Kind            string                    `json:"kind"`
	Command         string                    `json:"command,omitempty"`
	Path            string                    `json:"path,omitempty"`
	Destination     string                    `json:"destination,omitempty"`
	Mode            uint32                    `json:"mode,omitempty"`
	ContentHash     string                    `json:"contentHash,omitempty"`
	OriginalHash    string                    `json:"originalHash,omitempty"`
	Endpoint        string                    `json:"endpoint,omitempty"`
	HostFingerprint string                    `json:"hostFingerprint,omitempty"`
	PathProtection  bool                      `json:"pathProtection,omitempty"`
	Client          string                    `json:"client"`
}

// Peer is the process the local socket reported, not a caller-written label.
// It is filled by the broker before the owner reviews the request.
type Peer struct {
	PID      int    `json:"peerPid,omitempty"`
	Path     string `json:"peerPath,omitempty"`
	Bundle   string `json:"peerBundle,omitempty"`
	Instance string `json:"instance,omitempty"`
	CodeID   string `json:"codeId,omitempty"`
}

type Request struct {
	Activity *GrantActivity `json:"activity,omitempty"`
	Renewal  bool           `json:"renewal,omitempty"`
	// Renewals counts how many times this grant has been extended. An authority
	// that keeps being extended is worth seeing in the review and in the log.
	Renewals         int       `json:"renewals,omitempty"`
	ParentID         string    `json:"parentId,omitempty"`
	ParentGeneration string    `json:"parentGeneration,omitempty"`
	MediumReview     bool      `json:"mediumReview,omitempty"`
	OwnerIssued      bool      `json:"ownerIssued,omitempty"`
	OwnerSession     bool      `json:"ownerSession,omitempty"`
	ID               string    `json:"id"`
	Nonce            string    `json:"nonce"`
	Peer             Peer      `json:"peer,omitzero"`
	Operation        Operation `json:"operation"`
	Expires          time.Time `json:"expires"`
	Status           string    `json:"status"`
	// ContextRisk is set on guarded child requests when multi-step taint or an
	// optional System 1 judge escalates or annotates the operation.
	ContextRisk *ContextRiskSummary `json:"contextRisk,omitempty"`
}
type entry struct {
	// bucket is the caller identity the broker established for this request.
	bucket               string
	renewedFrom          string
	dormantAt            time.Time
	lastUsed             time.Time
	approvedAt           time.Time
	idleOverride         *int
	mediumReviewOverride *bool
	request              Request
	ticketHash           [32]byte
	used                 bool
	cancel               context.CancelFunc
	// sessionCtx tracks multi-step taint for an approved guarded parent grant.
	// It is released with the entry on revoke, expiry, or eviction.
	sessionCtx *operationrisk.SessionContext
	// hostOS feeds SessionScope for FormatJudgePrompt (train/serve alignment).
	hostOS string
}
type Manager struct {
	expired     []Request
	dormant     map[string]*entry
	renewals    map[string]RenewalChallenge
	delegations map[string]DelegationChallenge
	mu          sync.Mutex
	pending     map[string]*entry
	prove       func([]byte) ([]byte, error)
	now         func() time.Time
	judge       System1Judge
}

func New(prove func([]byte) ([]byte, error)) *Manager {
	return NewWithClock(prove, time.Now)
}

// NewWithClock supplies a concurrency-safe clock, useful for deterministic
// expiry tests. Production brokers use the default monotonic wall clock.
func NewWithClock(prove func([]byte) ([]byte, error), now func() time.Time) *Manager {
	return &Manager{pending: map[string]*entry{}, dormant: map[string]*entry{}, prove: prove, now: now}
}
func token() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// maxPendingPerClient bounds one caller's share of the approval queue.
const maxPendingPerClient = 16

func canonical(r Request) []byte {
	r.Status = ""
	r.Activity = nil
	b, _ := json.Marshal(r)
	return append([]byte("ssh-client/request/v1\x00"), b...)
}
func (m *Manager) Create(op Operation, ttl time.Duration) (Request, string, error) {
	return m.create(op, ttl, false, "", "")
}

// CreateFrom is Create for a caller the broker could identify itself, such as the
// process on the other end of the local socket. Its share of the queue is counted
// by that identity, so renaming the caller does not buy another sixteen slots.
func (m *Manager) CreateFrom(op Operation, ttl time.Duration, bucket string) (Request, string, error) {
	return m.create(op, ttl, false, bucket, "")
}

// CreateFromPeer is CreateFrom for a caller the broker identified on the local
// socket: the owner sees the process, not only the label it typed.
func (m *Manager) CreateFromPeer(op Operation, ttl time.Duration, bucket string, peer Peer) (Request, string, error) {
	return m.createFor(op, ttl, false, bucket, "", peer)
}

// CreateOwner is reached only after the broker verifies a signed one-use
// owner challenge. Caller labels cannot select this scope.
func (m *Manager) CreateOwner(op Operation) (Request, string, error) {
	return m.create(op, 15*time.Minute, true, "", "")
}

// CreateOwnerFromPeer is CreateOwner for a caller the broker identified on the
// local socket. The peer is supplied from the accepted connection, never from
// an operation or request field written by the client.
func (m *Manager) CreateOwnerFromPeer(op Operation, peer Peer) (Request, string, error) {
	return m.createFor(op, 15*time.Minute, true, "", "", peer)
}

func (m *Manager) create(op Operation, ttl time.Duration, owner bool, bucket, parentID string) (Request, string, error) {
	return m.createFor(op, ttl, owner, bucket, parentID, Peer{})
}

// createFor publishes the request with its peer in the same critical section,
// so a concurrent List or Get never observes a request without its process.
// A delegated child inherits its parent's peer instead.
func (m *Manager) createFor(op Operation, ttl time.Duration, owner bool, bucket, parentID string, peer Peer) (Request, string, error) {
	if !owner && op.Route.Temporary() {
		return Request{}, "", errors.New("本次线路仅允许已验证的所有者操作")
	}
	if err := validateFields(op); err != nil {
		return Request{}, "", err
	}
	if len(op.Command) > 32768 || len(op.Path) > 4096 || len(op.Destination) > 4096 || len(op.Client) > 128 || len(op.Host) > 128 {
		return Request{}, "", errors.New("操作字段超过上限")
	}
	if ttl <= 0 || ttl > 15*time.Minute || op.Host == "" || op.Client == "" {
		return Request{}, "", errors.New("授权需指定服务器、申请方和不超过15分钟的期限")
	}
	if op.UnlockIntent != "" && ((op.Kind != "grant" && op.Kind != "exec") || parentID != "" || owner || len(op.UnlockIntent) != 32) {
		return Request{}, "", ErrDenied
	}
	if op.ServerStatus && (op.Kind != "shell" && op.Kind != "docker-terminal" || op.Command != "") {
		return Request{}, "", errors.New("自动服务器状态仅用于终端连接，并且只运行固定读取命令")
	}
	if op.Kind != "exec" && op.Command != "" {
		return Request{}, "", errors.New("仅执行命令操作可以包含命令内容")
	}
	if op.Kind != "file-attributes" && op.Attributes != (fileattrs.Change{}) {
		return Request{}, "", errors.New("仅属性修改操作可以携带文件属性变更")
	}
	if op.Kind != "docker-logs" && op.Kind != "docker-terminal" && op.Docker != (serverops.DockerRequest{}) {
		return Request{}, "", errors.New("普通操作不能携带 Docker 目标")
	}
	if op.Kind != "compose-plan" && op.Kind != "compose-update" && op.Compose != (serverops.ComposeRequest{}) {
		return Request{}, "", errors.New("普通操作不能携带 Compose 目标")
	}
	switch op.Kind {
	case "tunnel":
		if e := op.Tunnel.Validate(); e != nil {
			return Request{}, "", e
		}
	case "docker-logs", "docker-terminal":
		if err := op.Docker.Validate(op.Kind); err != nil {
			return Request{}, "", err
		}
	case "compose-plan", "compose-update":
		if err := op.Compose.Validate(op.Kind == "compose-update"); err != nil {
			return Request{}, "", err
		}
	case "file-attributes":
		if op.Path == "" || op.Path == "/" || op.Mode != 0 || op.Destination != "" {
			return Request{}, "", errors.New("文件属性操作目标无效")
		}
		if err := op.Attributes.Validate(); err != nil {
			return Request{}, "", err
		}
	case "grant":
		if op.Grant.SkipMediumReview {
			return Request{}, "", ErrDenied
		}
		if owner || op.Command != "" || op.Path != "" || op.Destination != "" || op.ServerStatus || op.ContentHash != "" || op.OriginalHash != "" || op.TransferID != "" || op.Size != 0 || op.Offset != 0 || op.Mode != 0 {
			return Request{}, "", errors.New("会话授权只能指定服务器和授权范围")
		}
		if err := op.Grant.Validate(); err != nil {
			return Request{}, "", err
		}
	case "mkdir", "rename", "remove", "chmod":
		if op.Path == "" || op.Path == "/" || (op.Kind == "rename" && op.Destination == "") || op.Mode > 0777 {
			return Request{}, "", errors.New("文件操作目标、名称或权限无效")
		}
	case "exec":
		if op.Command == "" {
			return Request{}, "", errors.New("命令不能为空")
		}
	case "put-resume", "get-resume":
		if op.Path == "" || op.TransferID == "" || op.Offset < 0 || op.Size < 0 {
			return Request{}, "", errors.New("续传参数不完整")
		}
		if op.Kind == "put-resume" && op.ContentHash == "" {
			return Request{}, "", errors.New("上传需要内容指纹")
		}
	case "list", "file-info", "get", "put", "replace":
		if op.Path == "" {
			return Request{}, "", errors.New("路径不能为空")
		}
		if (op.Kind == "put" || op.Kind == "replace") && op.ContentHash == "" {
			return Request{}, "", errors.New("上传需绑定文件SHA256")
		}
		if op.Kind == "replace" && op.OriginalHash == "" {
			return Request{}, "", errors.New("覆盖保存需绑定原文件SHA256")
		}
	case "shell", "monitor", "upgrade-preview":
		if op.Kind == "monitor" && op.Command != "" {
			return Request{}, "", errors.New("监控仅运行固定采样命令")
		}
	default:
		return Request{}, "", errors.New("不支持的操作")
	}
	if op.Kind != "grant" && op.Grant != (GrantScope{}) {
		return Request{}, "", errors.New("普通操作不能携带会话授权")
	}
	// Phase 1: under lock, prune and prove the parent still allows this op
	// (host/fingerprint/roots) and is not a duplicate pending review. Only then
	// snapshot sessionCtx/judge for a single out-of-lock assessment.
	var (
		guardedAssessment *operationrisk.ContextualAssessment
		sessionCtx        *operationrisk.SessionContext
		judge             System1Judge
		needAssess        bool
	)
	m.mu.Lock()
	m.prune()
	var parent *entry
	if parentID != "" {
		parent = m.pending[parentID]
		if parent == nil || !grantAllows(parent.request, op) {
			m.mu.Unlock()
			return Request{}, "", ErrDenied
		}
		bucket = parent.bucket
		if parent.request.Operation.Grant.Permission == "guarded" {
			candidate := op
			candidate.Client = ""
			for _, existing := range m.pending {
				previous := existing.request.Operation
				previous.Client = ""
				if existing.request.ParentID == parentID && existing.request.Status == "pending" && previous == candidate {
					m.mu.Unlock()
					return Request{}, "", ErrReviewPending
				}
			}
			if parent.sessionCtx != nil {
				sessionCtx, judge, needAssess = parent.sessionCtx, m.judge, true
			}
		}
		ttl = min(ttl, parent.request.Expires.Sub(m.now()))
	}
	m.mu.Unlock()

	// Phase 2: optional System 1 + context assessment outside m.mu so a slow
	// judge cannot freeze unrelated approval traffic. checkAutomation already
	// applied deterministic High rules without the judge.
	if needAssess {
		assessment := assessGuarded(sessionCtx, judge, op)
		if assessment.Level == operationrisk.High {
			m.RecordOutcome(parentID, op, "denied", -1)
			reason := assessment.Reason
			if reason == "" {
				reason = "上下文高风险操作"
			}
			return Request{}, "", fmt.Errorf("%w：%s", ErrContextHighRisk, reason)
		}
		guardedAssessment = &assessment
	}

	// Phase 3: re-lock, re-validate parent, then enqueue.
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	parent = nil
	if parentID != "" {
		parent = m.pending[parentID]
		if parent == nil || !grantAllows(parent.request, op) {
			return Request{}, "", ErrDenied
		}
		bucket = parent.bucket
		if parent.request.Operation.Grant.Permission == "guarded" {
			candidate := op
			candidate.Client = ""
			for _, existing := range m.pending {
				previous := existing.request.Operation
				previous.Client = ""
				if existing.request.ParentID == parentID && existing.request.Status == "pending" && previous == candidate {
					return Request{}, "", ErrReviewPending
				}
			}
			if needAssess && parent.sessionCtx != sessionCtx {
				// Parent session context was replaced; do not apply a stale assess.
				return Request{}, "", ErrDenied
			}
		}
		ttl = min(ttl, parent.request.Expires.Sub(m.now()))
	}
	if len(m.pending) >= maxPending && !m.evictFinishedLocked() {
		return Request{}, "", errors.New("待处理授权过多")
	}
	// One caller cannot fill the queue and push everyone else's request out of
	// the owner's view. The bucket is the caller identity the broker established;
	// without one, the label it reports is all there is.
	queued := 0
	for _, e := range m.pending {
		if e.request.Status != "pending" {
			continue
		}
		same := e.bucket == bucket && e.request.Operation.Client == op.Client
		if bucket != "" {
			same = e.bucket == bucket
		}
		if same {
			queued++
			if queued >= maxPendingPerClient {
				return Request{}, "", errors.New("该申请方待处理请求过多，请先处理或撤销")
			}
		}
	}
	r := Request{OwnerIssued: owner, OwnerSession: owner && (op.Kind == "shell" || op.Kind == "tunnel" || op.Kind == "docker-terminal" || op.Kind == "docker-logs" && op.Docker.Follow), ID: token(), Nonce: token(), Peer: peer, Operation: op, Expires: m.now().Add(ttl).UTC(), Status: "pending"}
	if parent != nil {
		r.ParentID, r.Peer = parentID, parent.request.Peer
		r.Expires = minTime(r.Expires, parent.request.Expires)
		scope := parent.request.Operation.Grant
		if scope.Permission == "guarded" {
			r.MediumReview = parent.confirmsMediumReview()
			r.ParentGeneration = parent.request.Generation()
			base := operationrisk.Assess(op.Kind, op.Command, op.Path, op.Destination)
			if guardedAssessment != nil {
				assessment := *guardedAssessment
				r.ContextRisk = contextRiskFrom(assessment)
				contextEscalated := assessment.Level > base.Level || len(assessment.Patterns) > 0 || len(assessment.Correctness) > 0
				switch {
				case assessment.Level == operationrisk.Low:
					r.Status = "approved"
				case contextEscalated:
					// Multi-step escalation always needs a fresh human review,
					// even when the owner opted out of medium file confirmation.
					r.Status = "pending"
					r.MediumReview = true
				case !r.MediumReview && operationrisk.ReviewOptionalMutation(op.Kind, op.Path, op.Destination):
					r.Status = "approved"
				}
			} else if base.Level == operationrisk.Low ||
				!r.MediumReview && operationrisk.ReviewOptionalMutation(op.Kind, op.Path, op.Destination) {
				r.Status = "approved"
			}
		} else {
			// Non-guarded parent grants mint approved child tickets directly.
			r.Status = "approved"
		}
		if r.Status == "approved" {
			parent.lastUsed = m.now()
		}
	}
	t := token()
	m.pending[r.ID] = &entry{request: r, ticketHash: sha256.Sum256([]byte(t)), bucket: bucket}
	return r, t, nil
}

// maxPending bounds the approval queue, including retained finished history.
const maxPending = 128

// evictFinishedLocked drops the oldest finished record to make room. Finished
// history must not block browsing, transfers or renewals; pending, approved and
// running authority is never evicted. The caller holds m.mu.
func (m *Manager) evictFinishedLocked() bool {
	oldest := ""
	var expires time.Time
	for id, e := range m.pending {
		if terminalStatus(e.request.Status) && (oldest == "" || e.request.Expires.Before(expires)) {
			oldest, expires = id, e.request.Expires
		}
	}
	if oldest == "" {
		return false
	}
	delete(m.pending, oldest)
	return true
}

// terminalStatus reports a decision that no later state change may overwrite.
func terminalStatus(status string) bool {
	switch status {
	case "finished", "denied", "revoked", "withdrawn":
		return true
	}
	return false
}
func (m *Manager) prune() {
	for id, e := range m.pending {
		if e.request.Operation.Kind == "grant" && (!m.now().Before(e.request.Expires) || e.request.Status == "approved" && e.idleSeconds() > 0 && !m.now().Before(e.lastUsed.Add(time.Duration(e.idleSeconds())*time.Second))) {
			if e.request.Status == "pending" || e.request.Status == "approved" {
				r := e.snapshot()
				r.Status = "expired"
				m.expired = append(m.expired, r)
			}
			m.cancelChildren(id)
			delete(m.pending, id)
			// Preserve the old approved scope after natural expiry or an
			// unanswered renewal. Denial and revocation never enable renewal.
			if e.request.Operation.Grant.Permission != MaintenancePermission && (e.request.Status == "approved" || e.request.Status == "pending" && e.request.Renewal) {
				e.request.Status = "expired"
				e.dormantAt = m.now()
				m.dormant[id] = e
			}
			continue
		}
		if !(e.request.OwnerSession && e.request.Status == "running") && !m.now().Before(e.request.Expires) {
			if e.request.Status == "pending" || e.request.Status == "approved" || e.request.Status == "running" {
				r := e.snapshot()
				r.Status = "expired"
				m.expired = append(m.expired, r)
			}
			if e.cancel != nil {
				e.cancel()
			}
			delete(m.pending, id)
		}
	}
	m.pruneRenewals()
}

// DrainExpired reports each authority expiry once, including expiries noticed
// by another manager method before the broker's next scheduled sweep.
func (m *Manager) DrainExpired() []Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.expired
	m.expired = nil
	return rows
}

// Configuration changes invalidate only grants pinned to the changed host.
func (m *Manager) InvalidateHost(host string) {
	m.invalidateHost(host, false)
}

// Policy-only edits revoke untrusted authority while keeping the owner's
// existing terminal available. Endpoint/credential changes still revoke both.
func (m *Manager) InvalidateAutomationHost(host string) {
	m.invalidateHost(host, true)
}

func (m *Manager) invalidateHost(host string, automationOnly bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, e := range m.pending {
		if e.request.Operation.Host == host && (!automationOnly || !e.request.OwnerIssued) {
			if e.cancel != nil {
				e.cancel()
			}
			delete(m.pending, id)
		}
	}
	for id, e := range m.dormant {
		if e.request.Operation.Host == host {
			delete(m.dormant, id)
		}
	}
	for id, c := range m.renewals {
		if c.Operation.Host == host {
			delete(m.renewals, id)
		}
	}
	for id, c := range m.delegations {
		if c.Operation.Host == host {
			delete(m.delegations, id)
		}
	}
}
func (m *Manager) List() []Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	out := make([]Request, 0, len(m.pending))
	for _, e := range m.pending {
		out = append(out, e.snapshot())
	}
	return out
}
func (m *Manager) Get(id string) (Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	e, ok := m.pending[id]
	if !ok {
		return Request{}, ErrDenied
	}
	return e.snapshot(), nil
}

// A ticket grants visibility only into its own operation, including after it
// was consumed for execution. It never grants global queue or host visibility.
func (m *Manager) GetForTicket(id, ticket string) (Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	e := m.pending[id]
	if e == nil {
		e = m.dormant[id]
	}
	h := sha256.Sum256([]byte(ticket))
	if e == nil || ticket == "" || !hmac.Equal(h[:], e.ticketHash[:]) {
		return Request{}, ErrDenied
	}
	return e.snapshot(), nil
}
func Proof(r Request, prove func([]byte) ([]byte, error)) ([]byte, error) { return prove(canonical(r)) }
func (m *Manager) Decide(id string, allow bool, proof []byte) error {
	return m.DecideWithLifetime(id, allow, 0, 0, proof)
}

// MaxGrantLifetime bounds a session the owner grants in one decision. The
// owner chooses the duration; a caller's request only suggests one.
const MaxGrantLifetime = 24 * 60 * 60

// DecideWithLifetime verifies the owner's chosen duration on a copy before
// committing the decision. A zero lifetime keeps the requested one.
func (m *Manager) DecideWithLifetime(id string, allow bool, lifetimeSeconds, idleSeconds int, proof []byte) error {
	return m.DecideWithTerms(id, allow, lifetimeSeconds, idleSeconds, false, proof)
}

func (r Request) InitialGrant() bool {
	return r.Status == "pending" && r.Operation.Kind == "grant" && !r.OwnerIssued && !r.OwnerSession && !r.Renewal && r.ParentID == ""
}

func (r Request) PendingExternalOperation() bool {
	return r.Status == "pending" && r.Operation.Kind != "grant" && !r.OwnerIssued && !r.OwnerSession && !r.Renewal
}

func (r Request) LockedCommand() bool {
	return r.PendingExternalOperation() && r.ParentID == "" && r.Operation.Kind == "exec" && r.Operation.Command != "" && len(r.Operation.UnlockIntent) == 32
}

// A denial certificate can never sign an allow decision.
func DenialAuthority(sessionID string) []byte {
	return []byte("smallssh/deny-external-operation/v1\x00" + sessionID)
}

// The service and broker observe the same process. Only the broker fills the
// display path. The final decision separately signs the broker's ID and nonce.
func LockedCommandAuthority(sessionID string, r Request) []byte {
	peer := r.Peer
	peer.Path = ""
	payload, _ := json.Marshal(struct {
		Lease     string
		Peer      Peer
		Operation Operation
	}{sessionID, peer, r.Operation})
	return append([]byte("smallssh/approve-locked-command/v1\x00"), payload...)
}

// ReviewedTerms produces the exact generation and terms covered by a decision signature.
func ReviewedTerms(reviewed Request, allow bool, lifetimeSeconds, idleSeconds int, skipMediumReview bool) (Request, error) {
	if skipMediumReview {
		if !allow || reviewed.Operation.Kind != "grant" || reviewed.Operation.Grant.Permission != "guarded" {
			return Request{}, ErrDenied
		}
	}
	if allow && reviewed.Operation.Kind == "grant" {
		reviewed.Operation.Grant.SkipMediumReview = skipMediumReview
	}
	if allow && lifetimeSeconds > 0 {
		if reviewed.Operation.Kind != "grant" || lifetimeSeconds < 60 || lifetimeSeconds > MaxGrantLifetime {
			return Request{}, ErrDenied
		}
		scope := reviewed.Operation.Grant
		scope.LifetimeSeconds = lifetimeSeconds
		if idleSeconds > 0 && idleSeconds <= lifetimeSeconds {
			scope.IdleSeconds = idleSeconds
		}
		if scope.IdleSeconds > lifetimeSeconds {
			scope.IdleSeconds = lifetimeSeconds
		}
		reviewed.Operation.Grant = scope
	}
	if allow && reviewed.Operation.Kind == "grant" && reviewed.Operation.Grant.Validate() != nil {
		return Request{}, ErrDenied
	}
	return reviewed, nil
}

func InitialReviewAuthority(sessionID string) []byte {
	return []byte("smallssh/initial-grant-review/v1\x00" + sessionID)
}

func (m *Manager) DecideWithTerms(id string, allow bool, lifetimeSeconds, idleSeconds int, skipMediumReview bool, proof []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	e, ok := m.pending[id]
	if !ok || e.request.Status != "pending" {
		return ErrDenied
	}
	reviewed, err := ReviewedTerms(e.request, allow, lifetimeSeconds, idleSeconds, skipMediumReview)
	if err != nil {
		return err
	}
	if reviewed.ParentID != "" {
		parent := m.pending[reviewed.ParentID]
		if parent == nil || !grantAllows(parent.request, reviewed.Operation) {
			return ErrDenied
		}
	}
	message := append(canonical(reviewed), byte(0))
	if allow {
		message[len(message)-1] = 1
	}
	expected, err := m.prove(message)
	if err != nil || !hmac.Equal(expected, proof) {
		return ErrDenied
	}
	e.request = reviewed
	if allow {
		e.request.Status = "approved"
		if e.request.Operation.Kind == "grant" {
			e.request.Expires = m.now().Add(time.Duration(e.request.Operation.Grant.LifetimeSeconds) * time.Second).UTC()
			e.lastUsed = m.now()
			e.approvedAt = m.now()
			e.idleOverride = nil
			e.mediumReviewOverride = nil
			initGuardedSessionContext(e)
		} else if parent := m.pending[e.request.ParentID]; parent != nil {
			// A fresh owner decision is activity; merely queueing an
			// unapproved request must not keep an idle session alive.
			parent.lastUsed = m.now()
		}
	} else {
		e.request.Status = "denied"
		if parent := m.pending[e.request.ParentID]; parent != nil {
			m.recordOutcomeLocked(parent, e.request.Operation, "denied", -1)
		}
	}
	return nil
}
func DecisionProof(r Request, allow bool, prove func([]byte) ([]byte, error)) ([]byte, error) {
	b := append(canonical(r), byte(0))
	if allow {
		b[len(b)-1] = 1
	}
	return prove(b)
}

// Start atomically consumes the ticket. The deadline also cancels work in progress.
func (m *Manager) Start(parent context.Context, id, ticket string) (context.Context, Operation, context.CancelFunc, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	e, ok := m.pending[id]
	hash := sha256.Sum256([]byte(ticket))
	if !ok || e.used || e.request.Operation.Kind == "grant" || e.request.Status != "approved" || !hmac.Equal(hash[:], e.ticketHash[:]) {
		return nil, Operation{}, nil, ErrDenied
	}
	e.used = true
	if parent := m.pending[e.request.ParentID]; e.request.ParentID != "" && parent != nil {
		// Running delegated work is session activity, like its approval.
		parent.lastUsed = m.now()
	}
	var ctx context.Context
	var cancel context.CancelFunc
	if e.request.OwnerSession {
		ctx, cancel = context.WithCancel(parent)
	} else {
		ctx, cancel = context.WithDeadline(parent, e.request.Expires)
	}
	e.cancel = cancel
	e.request.Status = "running"
	return ctx, e.request.Operation, cancel, nil
}
func (m *Manager) Revoke(id string, proof []byte) error {
	_, _, err := m.RevokeRequest(id, proof)
	return err
}

// RevokeRequest is Revoke returning the record as it stands after the call,
// for the caller's audit. changed is false when the record had already ended:
// a denial, withdrawal or finish is never rewritten as a revocation.
func (m *Manager) RevokeRequest(id string, proof []byte) (Request, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	e, ok := m.pending[id]
	if !ok {
		e, ok = m.dormant[id]
	}
	if !ok {
		return Request{}, false, ErrDenied
	}
	b := append(canonical(e.request), []byte("\x00revoke")...)
	expected, err := m.prove(b)
	if err != nil || !hmac.Equal(expected, proof) {
		return Request{}, false, ErrDenied
	}
	return m.endLocked(id, e, "revoked")
}

// endLocked moves a live or dormant record to a terminal status and stops its
// work and children. A record already in a terminal status keeps it. The
// caller holds m.mu.
func (m *Manager) endLocked(id string, e *entry, status string) (Request, bool, error) {
	changed := !terminalStatus(e.request.Status)
	if changed {
		e.request.Status = status
	}
	m.cancelChildren(id)
	if e.cancel != nil {
		e.cancel()
	}
	return e.snapshot(), changed, nil
}
func RevokeProof(r Request, prove func([]byte) ([]byte, error)) ([]byte, error) {
	return prove(append(canonical(r), []byte("\x00revoke")...))
}
func (m *Manager) Lock() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.pending {
		if e.cancel != nil {
			e.cancel()
		}
	}
	m.pending = map[string]*entry{}
	m.delegations = nil
	m.dormant = map[string]*entry{}
	m.renewals = nil
}

func (m *Manager) Finish(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.pending[id]; e != nil && e.request.Status == "running" {
		e.request.Status = "finished"
		if e.cancel != nil {
			e.cancel()
		}
	}
}

// Withdraw lets the ticket holder cancel its own operation or parent session.
// A parent's withdrawal ticket may be in its protected client session file;
// neither kind of ticket can approve or extend authority.
func (m *Manager) Withdraw(id, ticket string) error {
	_, _, err := m.WithdrawRequest(id, ticket)
	return err
}

// WithdrawRequest is Withdraw returning the record as it stands after the
// call, including a dormant session's. changed is false when the record had
// already ended and kept its terminal status.
func (m *Manager) WithdrawRequest(id, ticket string) (Request, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	e, ok := m.pending[id]
	if !ok {
		e, ok = m.dormant[id]
	}
	h := sha256.Sum256([]byte(ticket))
	if !ok || !hmac.Equal(h[:], e.ticketHash[:]) {
		return Request{}, false, ErrDenied
	}
	return m.endLocked(id, e, "withdrawn")
}

func pairingFingerprint(key []byte) string {
	h := sha256.Sum256(key)
	s := hex.EncodeToString(h[:8])
	return s[:4] + " " + s[4:8] + " " + s[8:12] + " " + s[12:]
}
