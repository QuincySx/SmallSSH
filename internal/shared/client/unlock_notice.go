package client

import (
	"context"
	"errors"
	"sshclient/internal/core/approval"
	"sshclient/internal/shared/protocol"
	"time"
)

var ErrVaultLocked = errors.New("保险库已锁定，请在 SmallSSH 解锁后重试")

func (c Client) notifyVaultLocked(ctx context.Context, original error) error {
	if ctx.Err() != nil {
		return original
	}
	sdk := ServiceClient{Dir: c.Dir, Executable: c.ServiceExecutable}
	if sdk.Executable == "" {
		local, err := NewLocalService(c.Dir)
		if err != nil {
			return original
		}
		sdk = local.Client()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if locked, err := sdk.RequestUnlock(ctx); err == nil && locked {
		return ErrVaultLocked
	}
	return original
}

func (r *ServiceStatusReader) LockedGrant() *protocol.LockedGrant { return r.lockedGrant }

func (r *ServiceStatusReader) exchangeGrant(ctx context.Context, q protocol.ServiceMessage) (protocol.ServiceMessage, error) {
	if err := ctx.Err(); err != nil {
		return protocol.ServiceMessage{}, err
	}
	stop := context.AfterFunc(ctx, r.Close)
	defer stop()
	if err := r.wire.Conn.SetDeadline(time.Now().Add(serviceCallTimeout)); err != nil {
		return protocol.ServiceMessage{}, err
	}
	q.Major, q.Minor, q.Epoch, q.Generation = protocol.ServiceProtocolMajor, r.minor, r.epoch, r.generation
	if err := r.wire.Send(q); err != nil {
		return protocol.ServiceMessage{}, serviceCallError(ctx, err)
	}
	var res protocol.ServiceMessage
	if err := r.wire.Receive(&res); err != nil {
		return res, serviceCallError(ctx, err)
	}
	if res.Epoch != r.epoch || res.Minor != r.minor || res.Major != q.Major {
		return res, errors.New("服务审批响应无效")
	}
	if res.ErrorCode == "grant_denied" {
		return res, approval.ErrDenied
	}
	return res, serviceResponseError(res)
}

func (s ServiceClient) RefuseLockedGrant(ctx context.Context, id string) error {
	r, err := s.OpenStatusReader(ctx)
	if err != nil {
		return err
	}
	defer r.Close()
	res, err := r.exchangeGrant(ctx, protocol.ServiceMessage{Action: "refuseInitialGrant", ID: id})
	if err == nil && res.Action != "refuseInitialGrant" {
		return approval.ErrDenied
	}
	return err
}

func (c Client) waitForGrantUnlock(ctx context.Context, op approval.Operation, original error) (string, error) {
	sdk := ServiceClient{Dir: c.Dir, Executable: c.ServiceExecutable}
	if sdk.Executable == "" {
		local, err := NewLocalService(c.Dir)
		if err != nil {
			return "", original
		}
		sdk = local.Client()
	}
	r, err := sdk.OpenStatusReader(ctx)
	if err != nil {
		return "", original
	}
	defer r.Close()
	action, minor := "waitInitialGrant", protocol.ServiceInitialGrantMinor
	if op.Kind == "exec" {
		action, minor = "waitLockedCommand", protocol.ServiceLockedCommandMinor
	}
	if r.minor < minor {
		return "", c.notifyVaultLocked(ctx, original)
	}
	q := protocol.ServiceMessage{Action: action, LockedGrant: &protocol.LockedGrant{Command: op.Command, Host: op.Host, Client: op.Client, Scope: op.Grant}}
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	for {
		res, err := r.exchangeGrant(ctx, q)
		if err != nil {
			return "", err
		}
		switch res.Action {
		case "grantReady":
			return res.ID, nil
		case "unlockRequired":
			return "", c.notifyVaultLocked(ctx, original)
		case "grantWaiting":
			if op.Kind == "grant" && q.LockedGrant != nil && c.OnLockedGrant != nil {
				c.OnLockedGrant(op.Grant)
			}
			if op.Kind == "exec" && q.LockedGrant != nil && c.OnLockedCommand != nil {
				c.OnLockedCommand()
			}
			q.LockedGrant = nil
		default:
			return "", approval.ErrDenied
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}
