package testserver

import (
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestUnreadObservationsNeverBlockSessionsOrClose(t *testing.T) {
	s := New(t)
	client, err := ssh.Dial("tcp", s.Listener.Addr().String(), &ssh.ClientConfig{
		User: "fixture", Auth: []ssh.AuthMethod{ssh.PublicKeys(s.Key)},
		HostKeyCallback: ssh.FixedHostKey(s.Host.PublicKey()), Timeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := session.RequestPty("xterm", 24, 80, nil); err != nil {
		t.Fatal(err)
	}
	for i := range cap(s.Sizes) + 8 {
		if err := session.WindowChange(24, 81+i); err != nil {
			t.Fatal(err)
		}
	}
	stdin, err := session.StdinPipe() // the echo shell ends at end of input
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	if again, err := session.SendRequest("shell", true, nil); err != nil || again {
		t.Fatal("second shell on one channel accepted", again, err)
	}
	for range cap(s.Started) + 2 {
		other, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		if err := other.Shell(); err != nil {
			t.Fatal(err)
		}
	}
	answered := make(chan error, 1)
	go func() {
		_, err := session.SendRequest("unsupported@fixture", true, nil)
		answered <- err
	}()
	select {
	case err := <-answered:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("full observation channels stalled the session")
	}
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close waited on a blocked or untracked goroutine")
	}
}
