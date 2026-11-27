//go:build with_utls && with_quic && !with_grpc

package netroute

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net"
	"runtime/debug"
	"testing"
	"time"

	"sshclient/internal/testkit/testproxy"
)

// The runtime tags leave out with_grpc: VLESS gRPC has to work over sing-box's
// own HTTP/2 transport, with google.golang.org/grpc absent from the binary.
func TestVLESSGRPCRunsOnTheLiteTransportWithoutGRPCTag(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("test binary carries no build information")
	}
	for _, module := range info.Deps {
		if module.Path == "google.golang.org/grpc" {
			t.Fatal("google.golang.org/grpc is linked although with_grpc is not set")
		}
	}
	p := testproxy.New(t, "vless-grpc")
	echo := proxyFixture(t, func(c net.Conn) { _, _ = io.Copy(c, c) })
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	conn, err := Dial(ctx, echo, p)
	cancel()
	if err != nil {
		t.Fatal("VLESS gRPC dial", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	// Larger than one HTTP/2 DATA frame and one gRPC message chunk.
	payload := make([]byte, 96<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	written := make(chan error, 1)
	go func() { _, err := conn.Write(payload); written <- err }()
	echoed := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, echoed); err != nil {
		t.Fatal("VLESS gRPC echo", err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(echoed, payload) {
		t.Fatal("VLESS gRPC altered the stream")
	}
}
