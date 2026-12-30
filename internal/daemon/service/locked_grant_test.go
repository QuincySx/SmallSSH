package service_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/service"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/client"
	"sshclient/internal/shared/protocol"
	"sshclient/internal/testkit/testserver"
)

type initialReviewer struct {
	client.OwnerProof
	cert []byte
}

func (r initialReviewer) InitialReviewCertificate() []byte { return r.cert }

type operationReviewer struct {
	client.OwnerProof
	deny []byte
}

func (r operationReviewer) DenialCertificate() []byte { return r.deny }

func TestInitialGrantWaitsForSameClientAcrossUnlock(t *testing.T) {
	dir, exe := b03bTestDir(t), b03bExecutable(t)
	code, err := localipc.ExecutableCodeID(exe)
	if err != nil {
		t.Fatal(err)
	}
	host, err := service.OpenWithDesktopCodeForTesting(dir, code)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	sdk := client.ServiceClient{Dir: dir, Executable: exe}
	data := client.Client{Dir: dir, ServiceExecutable: exe}
	type result struct {
		r   approval.Request
		d   *client.Delegation
		err error
	}
	ask := func(ctx context.Context) (<-chan result, <-chan approval.GrantScope) {
		ch := make(chan result, 1)
		notices := make(chan approval.GrantScope, 1)
		c := data
		c.OnLockedGrant = func(s approval.GrantScope) { notices <- s }
		go func() {
			r, d, err := c.RequestSession(ctx, "fixture", "Synthetic client", "guarded", time.Hour, 15*time.Minute)
			ch <- result{r, d, err}
		}()
		return ch, notices
	}
	waiting := func(notices <-chan approval.GrantScope) *protocol.LockedGrant {
		t.Helper()
		var scope approval.GrantScope
		select {
		case scope = <-notices:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		reader, err := sdk.OpenStatusReader(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		if _, err = reader.Status(ctx); err != nil {
			t.Fatal(err)
		}
		g := reader.LockedGrant()
		if g == nil || g.Scope != scope || g.Peer.CodeID != code || g.Peer.PID != os.Getpid() || g.ID == "" {
			t.Fatalf("incorrect locked request %#v", g)
		}
		pathInfo, err := os.Stat(g.Peer.Path)
		exeInfo, exeErr := os.Stat(exe)
		if err != nil || exeErr != nil || !os.SameFile(pathInfo, exeInfo) {
			t.Fatalf("locked request path %q does not identify %q", g.Peer.Path, exe)
		}
		return g
	}

	left, disconnect := context.WithCancel(ctx)
	dropped, notice := ask(left)
	waiting(notice)
	disconnect()
	if got := <-dropped; !errors.Is(got.err, context.Canceled) {
		t.Fatal(got.err)
	}
	for {
		reader, err := sdk.OpenStatusReader(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = reader.Status(ctx)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		if reader.LockedGrant() == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	denied, notice := ask(ctx)
	g := waiting(notice)
	if err = sdk.RefuseLockedGrant(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if got := <-denied; !errors.Is(got.err, approval.ErrDenied) || host.Status().State != protocol.ServiceStateLocked {
		t.Fatal("denial unlocked or resumed the request", got.err)
	}

	source, err := vault.New([]byte("synthetic first grant"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	fake := testserver.New(t)
	if err = source.Put(fake.Profile()); err != nil {
		t.Fatal(err)
	}
	if err = vault.Save(vault.Path(dir), source, true); err != nil {
		t.Fatal(err)
	}
	done, notice := ask(ctx)
	g = waiting(notice)
	prep, err := sdk.PrepareOwner(ctx, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer prep.Close()
	owner, err := prep.Commit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	var got result
	select {
	case got = <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got.err != nil {
		t.Fatal(got.err)
	}
	defer got.d.Close()
	r := got.r
	if !r.InitialGrant() || r.Peer != g.Peer || r.Operation.Grant != g.Scope || r.Operation.UnlockIntent != g.ID {
		t.Fatal("unlock changed the application or approved it implicitly", r)
	}
	if err = data.DecideReviewedWithOwner(ctx, r, true, false, owner); err == nil {
		t.Fatal("generic owner approved initial grant")
	}
	bad := initialReviewer{owner, []byte("invalid")}
	if err = data.DecideReviewedWithOwner(ctx, r, true, false, bad); err == nil {
		t.Fatal("accepted a forged review certificate")
	}
	cert, err := source.Proof(approval.InitialReviewAuthority(owner.Info().ID))
	if err != nil {
		t.Fatal(err)
	}
	denyCert, err := source.Proof(approval.DenialAuthority(owner.Info().ID))
	if err != nil {
		t.Fatal(err)
	}
	source.Close()
	reviewer := initialReviewer{owner, cert}
	changed := r
	changed.Operation.Host = "different"
	if err = data.DecideReviewedWithOwner(ctx, changed, true, false, reviewer); err == nil {
		t.Fatal("accepted a substituted target")
	}
	if err = data.DecideReviewedWithTerms(ctx, r, true, false, 7200, 600, false, reviewer); err != nil {
		t.Fatal(err)
	}
	if err = data.Wait(ctx, r.ID, got.d.Ticket); err != nil {
		t.Fatal(err)
	}
	reply, err := data.CallWithSession(ctx, protocol.Message{Action: "sessionStatus", ID: r.ID, Ticket: got.d.Ticket}, got.d)
	if err != nil || reply.Request == nil || reply.Request.Operation.Grant.LifetimeSeconds != 7200 || reply.Request.Operation.Grant.IdleSeconds != 600 {
		t.Fatal("selected terms did not reach agent", err)
	}
	medium, mediumTicket, err := data.RequestDelegated(ctx, approval.Operation{Host: "fixture", Client: "Synthetic client", Kind: "exec", Command: "systemctl restart nginx"}, time.Minute, got.d)
	if err != nil || medium.Status != "pending" || medium.ParentID != r.ID {
		t.Fatal("missing child approval", err, medium)
	}
	if err = data.DecideReviewedWithOwner(ctx, medium, false, false, owner); err == nil {
		t.Fatal("generic owner denied a foreign operation")
	}
	proof, err := approval.DecisionProof(medium, true, owner.Proof)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = data.Call(ctx, protocol.Message{Action: "decide", ID: medium.ID, Allow: true, Proof: proof, OperationReviewCertificate: denyCert}); err == nil {
		t.Fatal("denial certificate allowed an operation")
	}
	resultCh := make(chan error, 1)
	go func() { resultCh <- data.Wait(ctx, medium.ID, mediumTicket) }()
	if err = data.DecideReviewedWithOwner(ctx, medium, false, false, operationReviewer{owner, denyCert}); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-resultCh:
		if !errors.Is(err, client.ErrOperationDenied) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("agent still waiting after denial")
	}
	if _, err = data.Start(ctx, medium.ID, mediumTicket, 0, 0); err == nil {
		t.Fatal("denied child executed")
	}
	child, ticket, err := data.RequestDelegated(ctx, approval.Operation{Host: "fixture", Client: "Synthetic client", Kind: "exec", Command: "uname -a"}, time.Minute, got.d)
	if err != nil || child.Status != "approved" {
		t.Fatal("ordinary operation required another decision", err, child.Status)
	}
	stream, err := data.Start(ctx, child.ID, ticket, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var stdout, stderr bytes.Buffer
	exitCode, _, err := stream.Copy(&stdout, &stderr)
	if err != nil || exitCode != 0 || !bytes.Contains(stdout.Bytes(), []byte("fixture stdout: uname -a")) {
		t.Fatal("agent did not continue on synthetic SSH server", exitCode, err)
	}
	another, d, err := data.RequestSession(ctx, "fixture", "Synthetic client", "read", time.Hour, 900*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err = data.DecideReviewedWithOwner(ctx, another, false, false, reviewer); err != nil {
		t.Fatal(err)
	}
	if err = data.Wait(ctx, another.ID, d.Ticket); err == nil {
		t.Fatal("denied unlocked request continued")
	}
}

func TestLockedGrantDetailsAndDenialRequireCompanionDesktop(t *testing.T) {
	dir, exe := b03bTestDir(t), b03bExecutable(t)
	host, err := service.OpenWithDesktopCodeForTesting(dir, "different-signed-desktop")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	submitted := make(chan struct{})
	done := make(chan error, 1)
	data := client.Client{Dir: dir, ServiceExecutable: exe, OnLockedGrant: func(approval.GrantScope) { close(submitted) }}
	go func() {
		_, _, err := data.RequestSession(ctx, "fixture", "unprivileged caller", "read", time.Hour, 900*time.Second)
		done <- err
	}()
	select {
	case <-submitted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	sdk := client.ServiceClient{Dir: dir, Executable: exe}
	reader, err := sdk.OpenStatusReader(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if _, err = reader.Status(ctx); err != nil || reader.LockedGrant() != nil {
		t.Fatal("anonymous status included locked grant", err)
	}
	if err = sdk.RefuseLockedGrant(ctx, "other"); err == nil {
		t.Fatal("anonymous caller refused the request")
	}
	cancel()
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestLockedCommandCertificateIsExactAndSingleUse(t *testing.T) {
	dir, exe := b03bTestDir(t), b03bExecutable(t)
	code, err := localipc.ExecutableCodeID(exe)
	if err != nil {
		t.Fatal(err)
	}
	host, err := service.OpenWithDesktopCodeForTesting(dir, code)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	data := client.Client{Dir: dir, ServiceExecutable: exe}
	sdk := client.ServiceClient{Dir: dir, Executable: exe}
	source, err := vault.New([]byte("synthetic locked exec"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	profile := testserver.New(t).Profile()
	if err = source.Put(profile); err != nil {
		t.Fatal(err)
	}
	if err = vault.Save(vault.Path(dir), source, true); err != nil {
		t.Fatal(err)
	}
	op := approval.Operation{Host: profile.ID, Client: "Synthetic requester", Kind: "exec", Command: "uname -a"}
	type result struct {
		r      approval.Request
		ticket string
		err    error
	}
	ask := func(wait context.Context) (<-chan result, protocol.LockedGrant) {
		t.Helper()
		notified := make(chan struct{})
		done := make(chan result, 1)
		c := data
		c.OnLockedCommand = func() { close(notified) }
		go func() { r, ticket, e := c.Request(wait, op, time.Minute); done <- result{r, ticket, e} }()
		select {
		case <-notified:
		case got := <-done:
			t.Fatal("unexpected early result", got.err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		reader, e := sdk.OpenStatusReader(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer reader.Close()
		for {
			_, e = reader.Status(ctx)
			if e != nil {
				t.Fatal(e)
			}
			g := reader.LockedGrant()
			if g != nil {
				if g.Command != op.Command || g.Host != op.Host || g.Client != op.Client || g.Scope != (approval.GrantScope{}) || g.ID == "" {
					t.Fatal("wrong command offered", g)
				}
				return done, *g
			}
			time.Sleep(time.Millisecond)
		}
	}
	refused, g := ask(ctx)
	if err = sdk.RefuseLockedGrant(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if res := <-refused; !errors.Is(res.err, approval.ErrDenied) || host.Status().State != protocol.ServiceStateLocked {
		t.Fatal("locked refusal failed", res.err)
	}
	done, g := ask(ctx)
	prepared, err := sdk.PrepareOwner(ctx, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	owner, err := prepared.Commit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	res := <-done
	if res.err != nil || !res.r.LockedCommand() || res.r.Operation.UnlockIntent != g.ID || res.r.Peer.Instance != g.Peer.Instance {
		t.Fatal("unlock lost the original request", res.err, res.r)
	}
	r := res.r
	// A valid lease alone cannot decide an external command. A command
	// certificate cannot transfer to a different target, process or text.
	if err = data.DecideReviewedWithOwner(ctx, r, true, false, owner); err == nil {
		t.Fatal("generic owner approved external exec")
	}
	for _, mutate := range []func(*approval.Request){func(x *approval.Request) { x.Operation.Command += " -x" }, func(x *approval.Request) { x.Operation.HostFingerprint = "other" }, func(x *approval.Request) { x.Peer.Instance = "another" }, func(x *approval.Request) { x.Operation.UnlockIntent = "different" }} {
		other := r
		mutate(&other)
		cert, e := source.Proof(approval.LockedCommandAuthority(owner.Info().ID, other))
		if e != nil {
			t.Fatal(e)
		}
		if e = data.DecideUnlockedCommand(ctx, r, owner, cert); e == nil {
			t.Fatal("accepted certificate for substituted request")
		}
	}
	cert, err := source.Proof(approval.LockedCommandAuthority(owner.Info().ID, r))
	if err != nil {
		t.Fatal(err)
	}
	source.Close()
	if err = data.DecideUnlockedCommand(ctx, r, owner, cert); err != nil {
		t.Fatal(err)
	}
	if err = data.Wait(ctx, r.ID, res.ticket); err != nil {
		t.Fatal(err)
	}
	op.UnlockIntent = g.ID
	replay, _, err := data.Request(ctx, op, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = data.DecideUnlockedCommand(ctx, replay, owner, cert); err == nil {
		t.Fatal("one unlock approved a second request")
	}
}
