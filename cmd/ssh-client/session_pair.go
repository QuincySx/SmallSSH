package main

import (
	"context"
	"errors"
	"io"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/shared/client"
	"sshclient/internal/shared/protocol"
)

// Calls on one stdio transport are serialized. Its grant outlives the connect
// call, but a cancelled call must withdraw an outstanding approval request.
type agentSession struct {
	lifetime context.Context
	client   client.Client
	label    string
	cancel   context.CancelFunc
}

func (s *agentSession) close() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.client.Delegation.Close()
	s.client.Delegation = nil
}

func (s *agentSession) connect(ctx context.Context, options cliSessionOptions, notices io.Writer) error {
	if d := s.client.Delegation; d != nil {
		if d.Host != options.host {
			return errors.New("请先关闭当前服务器会话")
		}
		status, err := s.client.CallWithSession(ctx, protocol.Message{Action: "sessionStatus", ID: d.ParentID, Ticket: d.Ticket}, d)
		if err == nil && status.Request != nil && status.Request.Status == "approved" {
			return nil
		}
		s.close()
		if err != nil {
			return err
		}
		return approval.ErrDenied
	}

	grantCtx, cancel := context.WithCancel(s.lifetime)
	stop := context.AfterFunc(ctx, cancel)
	c, grant, err := approvedCLISession(grantCtx, s.client, s.label, options, notices)
	stop()
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		cancel()
		grant.Close()
		return err
	}
	s.client, s.cancel = c, cancel
	return nil
}

func (s *agentSession) run(ctx context.Context, host string, q sessionInput) sessionOutput {
	if d := s.client.Delegation; d == nil || d.Host != host {
		return sessionOutput{ID: q.ID, Error: "请先连接这台服务器"}
	}
	return runSessionOperation(ctx, s.client, s.label, host, q)
}

func guardedSession(host string) cliSessionOptions {
	return cliSessionOptions{host: host, permission: "guarded", lifetime: 2 * time.Hour, idle: 15 * time.Minute}
}
