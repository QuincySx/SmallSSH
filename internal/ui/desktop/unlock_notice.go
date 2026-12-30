package desktop

import (
	"context"
	"time"

	"sshclient/internal/shared/client"
	"sshclient/internal/shared/protocol"
)

func (a *app) pollUnlockNotice(epoch uint64, reader *client.ServiceStatusReader) *client.ServiceStatusReader {
	if a.unlockService.Executable == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Second)
	defer cancel()
	fresh := reader == nil
	if fresh {
		var err error
		reader, err = a.unlockService.OpenStatusReader(ctx)
		if err != nil {
			return nil
		}
	}
	previous := reader.LockedGrant()
	status, err := reader.Status(ctx)
	if err != nil {
		reader.Close()
		a.postUI(func() {
			if !a.busy {
				a.setLockedGrant(epoch, nil)
			}
		})
		return nil
	}
	if status.State == protocol.ServiceStateLocked && (fresh || reader.LockedGrant() != nil || previous != nil) {
		grant := reader.LockedGrant()
		a.postUI(func() { a.setLockedGrant(epoch, grant) })
	}
	if status.State == protocol.ServiceStateLocked && reader.LockedGrant() == nil && status.UnlockNoticeUntil != nil {
		a.postUI(func() { a.showUnlockNotice(epoch, *status.UnlockNoticeUntil, time.Now()) })
	}
	return reader
}

func (a *app) showUnlockNotice(epoch uint64, until, now time.Time) {
	if a.online || a.create || a.epoch.Load() != epoch || a.presence.quitting || !a.startup.mayPopup() ||
		a.presence.effects == nil || !now.Before(until) || a.lastUnlockNotice.Equal(until) {
		return
	}
	a.lastUnlockNotice = until
	if a.lockedGrant != nil || a.presence.effects.mainNeedsRestore() || !a.isActive() {
		a.presence.effects.showUnlockPanel()
	}
}
