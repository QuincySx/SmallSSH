package localipc

import (
	"context"
	"crypto/tls"
	"os"
	"testing"
	"time"
)

func TestConnectVerifiedBoundsWritesAndClearsHandshakeDeadline(t *testing.T) {
	dir, err := os.MkdirTemp("", "ipc-t09-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	listener, err := Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	configuration, pin, err := ServerTLS()
	if err != nil {
		t.Fatal(err)
	}
	defer DestroyServerTLS(configuration)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	served := make(chan error, 1)
	go func() {
		raw, err := listener.Accept()
		if err != nil {
			served <- err
			return
		}
		connection := tls.Server(raw, configuration)
		defer connection.Close()
		server := &Wire{Conn: connection}
		var request map[string]string
		if err := server.Receive(&request); err != nil {
			served <- err
			return
		}
		// The reply arrives after a pause; a deadline left over from the
		// handshake or applied to reads would break long-lived streams.
		time.Sleep(200 * time.Millisecond)
		served <- server.Send(map[string]string{"reply": request["ping"]})
	}()
	wire, err := ConnectVerified(ctx, dir, pin)
	if err != nil {
		t.Fatal(err)
	}
	defer wire.Close()
	if wire.WriteTimeout != connectTimeout {
		t.Fatalf("ConnectVerified WriteTimeout = %v, want %v", wire.WriteTimeout, connectTimeout)
	}
	if err := wire.Send(map[string]string{"ping": "synthetic"}); err != nil {
		t.Fatal(err)
	}
	var reply map[string]string
	if err := wire.Receive(&reply); err != nil || reply["reply"] != "synthetic" {
		t.Fatalf("Receive = %v, %v", reply, err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
