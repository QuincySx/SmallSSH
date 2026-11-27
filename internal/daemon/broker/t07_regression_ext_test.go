package broker_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/client"
	"sshclient/internal/testkit/testserver"
)

func twoServerBroker(t *testing.T) (client.Client, *testserver.Server, *testserver.Server) {
	t.Helper()
	first, second := testserver.New(t), testserver.New(t)
	dir, err := os.MkdirTemp("", "ssh-client-t07-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err = localipc.Prepare(dir); err != nil {
		t.Fatal(err)
	}
	v, err := vault.New(pass)
	if err != nil {
		t.Fatal(err)
	}
	a, b := first.Profile(), second.Profile()
	a.ID, a.Name = "server-a", "Server A"
	b.ID, b.Name = "server-b", "Server B"
	v.Put(a)
	v.Put(b)
	if err = vault.Save(broker.VaultPath(dir), v, true); err != nil {
		t.Fatal(err)
	}
	v.Close()
	s, err := broker.Open(dir, pass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return client.Client{Dir: dir, Owner: s.OwnerVault()}, first, second
}

func startApproved(t *testing.T, c client.Client, op approval.Operation) (approval.Request, *client.Stream) {
	t.Helper()
	r, ticket := request(t, c, op)
	approve(t, c, r)
	stream, err := c.Start(context.Background(), r.ID, ticket, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.Close() })
	return r, stream
}

func copyWithin(t *testing.T, stream *client.Stream, limit time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { _, _, err := stream.Copy(io.Discard, io.Discard); done <- err }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("operation did not finish within %v", limit)
		return nil
	}
}

func TestWriteOnOneServerDoesNotBlockAnotherAndWaitersCancel(t *testing.T) {
	c, _, _ := twoServerBroker(t)
	root := t.TempDir()
	uploadDir := filepath.Join(root, "a-upload")
	if err := os.Mkdir(uploadDir, 0700); err != nil {
		t.Fatal(err)
	}
	body := []byte("held upload on server A")
	sum := sha256.Sum256(body)
	_, upload := startApproved(t, c, approval.Operation{Host: "server-a", Kind: "put", Path: testserver.RemotePath(filepath.Join(uploadDir, "file.txt")), ContentHash: hex.EncodeToString(sum[:]), Client: "T07"})
	if _, err := upload.Write(body[:4]); err != nil {
		t.Fatal(err)
	}
	// The temporary file appears only once the upload holds server A's lock.
	deadline := time.Now().Add(5 * time.Second)
	for {
		entries, _ := os.ReadDir(uploadDir)
		if len(entries) > 0 && strings.HasPrefix(entries[0].Name(), ".ssh-upload-") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("upload on server A never started writing")
		}
		time.Sleep(10 * time.Millisecond)
	}

	otherDir := filepath.Join(root, "b-dir")
	_, onB := startApproved(t, c, approval.Operation{Host: "server-b", Kind: "mkdir", Path: testserver.RemotePath(otherDir), Client: "T07"})
	if err := copyWithin(t, onB, 5*time.Second); err != nil {
		t.Fatal("write on server B failed while server A was busy:", err)
	}
	if _, err := os.Stat(otherDir); err != nil {
		t.Fatal("server B mkdir did not run:", err)
	}

	waitingDir := filepath.Join(root, "a-waiting")
	waiting, onA := startApproved(t, c, approval.Operation{Host: "server-a", Kind: "mkdir", Path: testserver.RemotePath(waitingDir), Client: "T07"})
	done := make(chan error, 1)
	go func() { _, _, err := onA.Copy(io.Discard, io.Discard); done <- err }()
	select {
	case err := <-done:
		t.Fatal("second write on server A did not wait for the held upload:", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := c.Decide(context.Background(), waiting.ID, false, true, pass); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("revoked waiter reported success")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("revoked waiter stayed blocked behind server A's write lock")
	}
	if _, err := os.Stat(waitingDir); !os.IsNotExist(err) {
		t.Fatal("revoked waiter still changed server A", err)
	}

	if _, err := upload.Write(body[4:]); err != nil {
		t.Fatal(err)
	}
	if err := upload.End(); err != nil {
		t.Fatal(err)
	}
	if err := copyWithin(t, upload, 5*time.Second); err != nil {
		t.Fatal("held upload failed after the waiter left:", err)
	}
	if got, err := os.ReadFile(filepath.Join(uploadDir, "file.txt")); err != nil || string(got) != string(body) {
		t.Fatal("upload content", string(got), err)
	}
}
