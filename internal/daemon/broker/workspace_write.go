package broker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/auditlog"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/snippet"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/protocol"
)

const (
	workspaceKindSnippetSave           = "snippet-save"
	workspaceKindSnippetDelete         = "snippet-delete"
	workspaceKindServerNoteSave        = "server-note-save"
	workspaceKindParameterHistorySave  = "parameter-history-save"
	workspaceKindParameterHistoryClear = "parameter-history-clear"
	workspaceMaxInputBytes             = 512
)

type preparedWorkspaceWrite struct {
	kind        string
	host        string
	object      string
	fingerprint string
	apply       func() error
}

func (s *Server) workspaceWrite(q Message, channel *callerChannel) (Message, error) {
	sessionID, ok := s.ownerQuerySession(q, channel)
	if !ok {
		return Message{}, s.ownerRequiredFailure(q, channel)
	}
	if q.WorkspaceChange == nil {
		return Message{}, errors.New("工作区写入载荷缺失")
	}
	ctx := s.ctx
	if channel != nil {
		ctx = channel.ctx
	}
	if q.WorkspaceChange.Kind == "ssh-identity-change" && channel != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go localipc.WatchDisconnect(ctx, channel.conn, cancel)
	}
	peer := approval.Peer{}
	if channel != nil {
		peer = channel.peer
	}
	action, err := s.prepareWorkspaceWrite(ctx, q.WorkspaceChange, sessionID == "", peer)
	if err != nil {
		return Message{}, err
	}

	request := approval.Request{
		OwnerIssued: true,
		ID:          q.Challenge,
		Peer:        peer,
		Operation:   approval.Operation{Kind: action.kind, Host: action.host, Client: "所有者", Path: action.object, HostFingerprint: action.fingerprint},
	}
	if err = s.auditRequest("workspace_write", &request); err != nil {
		return Message{}, err
	}

	writeErr := action.apply()
	outcome := "success"
	if !vault.WriteApplied(writeErr) {
		outcome = "failed"
	}
	if err = s.auditCompletion(&request, outcome, nil); err != nil {
		return Message{}, err
	}
	if writeErr != nil {
		return Message{}, writeErr
	}
	return Message{Action: "ok"}, nil
}

// ownerQuerySession is ownerQuery that also reports which managed owner
// session signed the query. An empty ID with ok means the root vault proof.
func (s *Server) ownerQuerySession(q Message, channel *callerChannel) (string, bool) {
	if q.Challenge == "" || !OwnerQueryAction(q.Action) {
		return "", false
	}
	return s.verifyOwnerChallenge(channel, q.Challenge, func(prove func([]byte) ([]byte, error)) ([]byte, error) {
		return OwnerQueryProof(q.Challenge, q, prove)
	}, q.Proof)
}

// grantPolicyTightens reports whether a change only adds review or shortens
// idle expiry. Grants belong to external callers, and only the root owner
// proof that approves them may relax their rules; see decide and revoke.
func grantPolicyTightens(current approval.Request, change approval.GrantPolicyChange) bool {
	if change.MediumReview != nil {
		return *change.MediumReview || !current.ConfirmsMediumReview()
	}
	if current.Activity == nil || change.IdleSeconds == 0 {
		return false
	}
	return current.Activity.IdleSeconds == 0 || change.IdleSeconds <= current.Activity.IdleSeconds
}

func (s *Server) prepareWorkspaceWrite(caller context.Context, change *protocol.WorkspaceChange, root bool, actors ...approval.Peer) (preparedWorkspaceWrite, error) {
	file := VaultPath(s.dir)
	switch change.Kind {
	case "host-trust":
		if change.HostTrust == nil {
			return preparedWorkspaceWrite{}, errors.New("服务器指纹载荷缺失")
		}
		trust := *change.HostTrust
		return preparedWorkspaceWrite{kind: change.Kind, host: trust.ID, fingerprint: trust.Fingerprint, apply: func() error {
			s.store.mu.Lock()
			defer s.store.mu.Unlock()
			err := s.store.vault.SaveHostTrust(file, trust)
			if !vault.WriteApplied(err) {
				return err
			}
			s.auth.approvals.InvalidateHost(trust.ID)
			s.invalidateRelayDependents(trust.ID)
			s.engine.conns.clear()
			s.engine.roots.clear()
			return err
		}}, nil
	case "grant-policy-change":
		if change.GrantPolicy == nil {
			return preparedWorkspaceWrite{}, errors.New("授权规则载荷缺失")
		}
		policy := *change.GrantPolicy
		return preparedWorkspaceWrite{kind: change.Kind, host: policy.ID, apply: func() error {
			s.auth.mu.Lock()
			defer s.auth.mu.Unlock()
			if !root {
				current, err := s.auth.approvals.Get(policy.ID)
				if err != nil || current.Nonce != policy.Nonce || !grantPolicyTightens(current, policy) {
					return approval.ErrDenied
				}
			}
			before, after, err := s.auth.approvals.SetGrantPolicy(policy)
			if err != nil {
				return err
			}
			name := ""
			if p, e := s.store.vault.Profile(after.Operation.Host); e == nil {
				name = p.Name
			}
			v := auditlog.Event{
				Time: time.Now().UTC(), Event: "grant_policy_changed", Kind: "grant", RequestID: after.ID,
				Generation: after.Generation(), Host: after.Operation.Host, HostName: name, Endpoint: after.Operation.Endpoint,
				Expires: after.Expires, IdleSeconds: after.Activity.IdleSeconds, Permission: after.Operation.Grant.Permission,
				MediumReview: after.Activity.MediumReview, Executable: after.Peer.Path, Bundle: after.Peer.Bundle,
				ExecutableID: after.Peer.CodeID, ProcessInstance: after.Peer.Instance, PeerPID: after.Peer.PID, Outcome: "success",
			}
			if policy.MediumReview == nil {
				v.PreviousIdle = &before.Activity.IdleSeconds
			} else {
				v.PreviousMediumReview = before.Activity.MediumReview
			}
			if v.MediumReview != nil {
				v.SkipMediumReview = !*v.MediumReview
			}
			if len(actors) > 0 {
				p := actors[0]
				v.ActorPID = p.PID
				v.ActorExecutable = auditText(p.Path, auditlog.MaxExecutablePathBytes)
				v.ActorInstance = auditText(p.Instance, 128)
				v.ActorCodeID = auditText(p.CodeID, 128)
			}
			if err := s.telemetry.audit.store.Append(v); err != nil {
				return s.failAudit(err)
			}
			s.auditExpiries()
			return nil
		}}, nil
	case "connections-reorder":
		if change.ConnectionOrder == nil {
			return preparedWorkspaceWrite{}, errors.New("连接排序载荷缺失")
		}
		order := *change.ConnectionOrder
		order.Items = append([]vault.ConnectionPlacement(nil), order.Items...)
		return preparedWorkspaceWrite{kind: change.Kind, apply: func() error {
			s.store.mu.Lock()
			defer s.store.mu.Unlock()
			return s.store.vault.SaveConnectionOrder(file, order)
		}}, nil
	case "ssh-identity-change":
		if change.Identity == nil {
			return preparedWorkspaceWrite{}, errors.New("密钥管理载荷缺失")
		}
		intent := *change.Identity
		return preparedWorkspaceWrite{kind: "ssh-key-" + intent.Action, host: intent.ID, object: intent.Name, apply: func() error {
			controller, err := s.identityController()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(caller, 2*time.Minute)
			defer cancel()
			if err = controller.Change(ctx, intent); err != nil {
				return err
			}
			// Pooled transports authenticated with the previous key set.
			s.engine.conns.clear()
			return nil
		}}, nil
	case "vnc-settings-save":
		if !workspaceIDValid(change.HostID) || change.VNC == nil {
			return preparedWorkspaceWrite{}, errors.New("VNC 设置载荷无效")
		}
		settings, host := *change.VNC, change.HostID
		if err := settings.Validate(); err != nil {
			return preparedWorkspaceWrite{}, err
		}
		return preparedWorkspaceWrite{kind: change.Kind, host: host, apply: func() error {
			s.store.mu.Lock()
			defer s.store.mu.Unlock()
			return s.store.vault.SaveVNCSettings(file, host, settings)
		}}, nil
	case "route-save", "route-delete":
		if change.Route == nil {
			return preparedWorkspaceWrite{}, errors.New("线路载荷缺失")
		}
		route, keep, remove := *change.Route, change.KeepRoutePassword, change.Kind == "route-delete"
		return preparedWorkspaceWrite{kind: change.Kind, apply: func() error {
			s.store.mu.Lock()
			defer s.store.mu.Unlock()
			sameTransport := false
			if keep && !remove {
				for _, saved := range s.store.vault.Routes() {
					if saved.ID == route.ID {
						sameTransport = saved.Proxy == route.Proxy.Public() && saved.Relay == route.Relay
					}
				}
			}
			err := s.store.vault.SaveRoute(file, route, keep, remove)
			if !vault.WriteApplied(err) {
				return err
			}
			// Existing streams retain their snapshot. Future dials and short
			// operations must not reuse transports built from the previous route.
			s.engine.conns.clear()
			s.engine.roots.clear()
			if !sameTransport {
				s.invalidateRouteDependents(route.ID)
			}
			return err
		}}, nil
	case workspaceKindSnippetSave:
		if change.Command == nil {
			return preparedWorkspaceWrite{}, errors.New("常用命令载荷缺失")
		}
		command := change.Command.Clone()
		command.History = nil
		if !workspaceIDValid(command.ID) {
			return preparedWorkspaceWrite{}, errors.New("命令 ID 无效")
		}
		if err := snippet.Validate(command); err != nil {
			return preparedWorkspaceWrite{}, err
		}
		size, err := workspaceResponseSize([]snippet.Command{command}, "")
		if err != nil {
			return preparedWorkspaceWrite{}, err
		}
		if size > workspacePageBudget {
			return preparedWorkspaceWrite{}, fmt.Errorf("单个常用命令超过 %d KiB 分页预算", workspacePageBudget>>10)
		}
		return preparedWorkspaceWrite{
			kind: workspaceKindSnippetSave,
			apply: func() error {
				return s.store.vault.SaveSnippet(file, command, false)
			},
		}, nil
	case workspaceKindSnippetDelete:
		if !workspaceIDValid(change.CommandID) {
			return preparedWorkspaceWrite{}, errors.New("命令 ID 无效")
		}
		commandID := change.CommandID
		return preparedWorkspaceWrite{
			kind: workspaceKindSnippetDelete,
			apply: func() error {
				return s.store.vault.SaveSnippet(file, snippet.Command{ID: commandID}, true)
			},
		}, nil
	case workspaceKindServerNoteSave:
		if !workspaceIDValid(change.HostID) {
			return preparedWorkspaceWrite{}, errors.New("服务器 ID 无效")
		}
		if change.Note == nil {
			return preparedWorkspaceWrite{}, errors.New("服务器备注载荷缺失")
		}
		hostID, note := change.HostID, *change.Note
		return preparedWorkspaceWrite{
			kind: workspaceKindServerNoteSave,
			host: hostID,
			apply: func() error {
				return s.store.vault.SaveServerNote(file, hostID, note)
			},
		}, nil
	case workspaceKindParameterHistorySave, "parameter-set-save", "parameter-set-delete":
		return s.prepareParameterHistoryWrite(file, change, false)
	case workspaceKindParameterHistoryClear:
		return s.prepareParameterHistoryWrite(file, change, true)
	default:
		return preparedWorkspaceWrite{}, errors.New("未知的工作区写入类型")
	}
}

func (s *Server) prepareParameterHistoryWrite(file string, change *protocol.WorkspaceChange, clear bool) (preparedWorkspaceWrite, error) {
	if change.Command == nil {
		return preparedWorkspaceWrite{}, errors.New("参数历史命令快照缺失")
	}
	command := change.Command.Clone()
	command.History = nil
	if !workspaceIDValid(command.ID) {
		return preparedWorkspaceWrite{}, errors.New("命令 ID 无效")
	}
	if !workspaceTargetValid(change.Target) {
		return preparedWorkspaceWrite{}, errors.New("目标标识无效")
	}
	if !workspaceSystemValid(change.System) {
		return preparedWorkspaceWrite{}, errors.New("系统类型无效")
	}
	target, system := change.Target, change.System
	if change.Kind == "parameter-set-save" || change.Kind == "parameter-set-delete" {
		name, remove := change.SetName, change.Kind == "parameter-set-delete"
		if !snippet.ValidSetName(name) || len(change.Inputs) > snippet.MaxArgs {
			return preparedWorkspaceWrite{}, errors.New("参数组无效")
		}
		inputs := append([]string(nil), change.Inputs...)
		return preparedWorkspaceWrite{kind: change.Kind, apply: func() error {
			return s.store.vault.SaveNamedParameterSet(file, command, target, system, name, inputs, remove)
		}}, nil
	}
	if clear {
		if change.Parameter < 0 || change.Parameter >= snippet.MaxArgs {
			return preparedWorkspaceWrite{}, fmt.Errorf("参数序号必须为 0 至 %d", snippet.MaxArgs-1)
		}
		parameter := change.Parameter
		return preparedWorkspaceWrite{
			kind: workspaceKindParameterHistoryClear,
			apply: func() error {
				return s.store.vault.SaveParameterHistory(file, command, target, system, nil, parameter)
			},
		}, nil
	}
	if len(change.Inputs) > snippet.MaxArgs {
		return preparedWorkspaceWrite{}, fmt.Errorf("参数输入最多 %d 个", snippet.MaxArgs)
	}
	for _, input := range change.Inputs {
		if len(input) > workspaceMaxInputBytes {
			return preparedWorkspaceWrite{}, fmt.Errorf("单个参数输入最多 %d 字节", workspaceMaxInputBytes)
		}
	}
	inputs := append([]string(nil), change.Inputs...)
	return preparedWorkspaceWrite{
		kind: workspaceKindParameterHistorySave,
		apply: func() error {
			return s.store.vault.SaveParameterHistory(file, command, target, system, inputs, -1)
		},
	}, nil
}

func workspaceIDValid(id string) bool {
	return id != "" && len(id) <= workspaceMaxIDBytes
}
