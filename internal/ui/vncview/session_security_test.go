package vncview

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/ws"
	"github.com/sagernet/ws/wsutil"
)

func TestViewerRejectsWrongAndPrefixSimilarSecrets(t *testing.T) {
	s, err := StartDirect(context.Background(), "192.0.2.10:5900", "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.ConfigureCredentials(Credentials{Password: "synthetic-secret", Remember: true}, nil)
	flip := func(secret string) string {
		last := "0"
		if strings.HasSuffix(secret, "0") {
			last = "1"
		}
		return secret[:len(secret)-1] + last
	}
	token := strings.Trim(s.prefix, "/")
	for _, path := range []string{"/" + flip(token) + "/", "/" + token[:len(token)-1] + "/", "/" + token + "0/", "/" + token, "/" + strings.ToUpper(token) + "/"} {
		response, err := http.Get(s.origin + path + "config.json")
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("token %q accepted: %d", path, response.StatusCode)
		}
	}
	client := viewerClient(t, s)
	// A second page that learns the URL later gets neither a grant nor the login.
	late, err := http.Get(s.URL())
	if err != nil {
		t.Fatal(err)
	}
	late.Body.Close()
	if late.StatusCode != http.StatusOK || len(late.Cookies()) != 0 {
		t.Fatal("viewer issued a second page grant")
	}
	grant := s.grant
	for _, cookie := range []string{"", grant[:len(grant)-1], grant + "0", flip(grant), strings.ToUpper(grant)} {
		for _, resource := range []string{"config.json", "socket", "clipboard", "fullscreen", "credentials"} {
			method := http.MethodGet
			if resource == "clipboard" || resource == "fullscreen" || resource == "credentials" {
				method = http.MethodPost
			}
			r, _ := http.NewRequest(method, s.URL()+resource, strings.NewReader("{}"))
			r.Header.Set("Origin", s.origin)
			r.Header.Set("Content-Type", "application/json")
			if cookie != "" {
				r.AddCookie(&http.Cookie{Name: grantCookie, Value: cookie})
			}
			response, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode != http.StatusUnauthorized || bytes.Contains(body, []byte("synthetic-secret")) {
				t.Errorf("%s with grant %q: %d", resource, cookie, response.StatusCode)
			}
		}
	}
	response, err := client.Get(s.URL() + "config.json")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("synthetic-secret")) {
		t.Fatal("granted page lost its configuration", response.StatusCode)
	}
}

func TestFirstSocketClaimsGrantAndLaterCallersNeedIt(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); io.Copy(io.Discard, conn) }()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	s, err := Start(ctx, listener.Addr().String(), "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	var granted string
	dialer := ws.Dialer{Header: ws.HandshakeHeaderHTTP(http.Header{"Origin": []string{s.origin}}), OnHeader: func(key, value []byte) error {
		if strings.EqualFold(string(key), "Set-Cookie") {
			granted = string(value)
		}
		return nil
	}}
	first, _, _, err := dialer.Dial(ctx, viewerSocketURL(s))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if !strings.HasPrefix(granted, grantCookie+"="+s.grant+";") || !strings.Contains(granted, "HttpOnly") || !strings.Contains(granted, "SameSite=Strict") || !strings.Contains(granted, "Path="+s.prefix) {
		t.Fatal("first socket did not receive a private grant", granted)
	}
	_, _, _, err = dialer.Dial(ctx, viewerSocketURL(s))
	var status ws.StatusError
	if !errors.As(err, &status) || int(status) != http.StatusUnauthorized {
		t.Fatal("second caller without the grant reached the viewer", err)
	}
	response, err := http.Get(s.URL() + "config.json")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatal("configuration served without the grant", response.StatusCode)
	}
}

func TestViewOnlySessionRefusesClipboard(t *testing.T) {
	s, err := StartDirect(context.Background(), "192.0.2.10:5900", "fixture", true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var calls atomic.Int32
	s.ConfigureClipboard(func(context.Context, bool, string) (string, error) {
		calls.Add(1)
		return "synthetic", nil
	})
	client := viewerClient(t, s)
	for _, body := range []string{`{"action":"write","text":"synthetic"}`, `{"action":"read"}`} {
		r, _ := http.NewRequest(http.MethodPost, s.URL()+"clipboard", strings.NewReader(body))
		r.Header.Set("Origin", s.origin)
		r.Header.Set("Content-Type", "application/json")
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Errorf("read-only viewer accepted %s: %d", body, response.StatusCode)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("read-only viewer reached the native clipboard")
	}
}

func TestViewerReplacementBoundsWaitForUnresponsiveTarget(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s, err := Start(ctx, listener.Addr().String(), "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dialer := viewerSocketDialer(t, s, viewerClient(t, s))
	first, _, _, err := dialer.Dial(ctx, viewerSocketURL(s))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	deadline, _ := ctx.Deadline()
	_ = listener.SetDeadline(deadline)
	target, err := listener.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	_ = target.SetDeadline(deadline)
	// The peer deliberately keeps its write side open. A replacement must
	// give it time to finish and still reconnect without manual intervention.
	start := time.Now()
	second, _, _, err := dialer.Dial(ctx, viewerSocketURL(s))
	if err != nil {
		t.Fatal("a new viewer could not connect", err)
	}
	defer second.Close()
	if time.Since(start) < viewerDrainTimeout {
		t.Fatal("replacement did not wait for the unresponsive peer")
	}
	if _, err := target.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("target never received the end of the first viewer's input", err)
	}
}

func TestReconnectReplacesOpenViewerWithoutConflict(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	var mu sync.Mutex
	active, peak := 0, 0
	targetClosed := make(chan int, 8)
	go func() {
		for n := 0; ; n++ {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			active++
			peak = max(peak, active)
			mu.Unlock()
			go func(n int) {
				defer func() {
					mu.Lock()
					active--
					mu.Unlock()
					targetClosed <- n
				}()
				defer conn.Close()
				io.Copy(conn, conn)
			}(n)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	s, err := Start(ctx, listener.Addr().String(), "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	dialer := viewerSocketDialer(t, s, viewerClient(t, s))
	echo := func(conn net.Conn, payload string) {
		t.Helper()
		if err := wsutil.WriteClientBinary(conn, []byte(payload)); err != nil {
			t.Fatal(err)
		}
		var received []byte
		for len(received) < len(payload) {
			data, op, err := wsutil.ReadServerData(conn)
			if err != nil || op != ws.OpBinary {
				t.Fatal("bridge lost data", op, err)
			}
			received = append(received, data...)
		}
		if string(received) != payload {
			t.Fatal("bridge changed data", string(received))
		}
	}
	first, _, _, err := dialer.Dial(ctx, viewerSocketURL(s))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	first.SetDeadline(time.Now().Add(5 * time.Second))
	echo(first, "first")
	// The old page has not closed its socket yet, as after a fast reconnect.
	second, _, _, err := dialer.Dial(ctx, viewerSocketURL(s))
	var status ws.StatusError
	if errors.As(err, &status) {
		t.Fatal("reconnect was refused", int(status))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	second.SetDeadline(time.Now().Add(5 * time.Second))
	echo(second, "second")
	select {
	case n := <-targetClosed:
		if n != 0 {
			t.Fatal("wrong target connection closed", n)
		}
	case <-ctx.Done():
		t.Fatal("replaced viewer kept its target connection")
	}
	frame, err := ws.ReadFrame(first)
	if err != nil || frame.Header.OpCode != ws.OpClose {
		t.Fatal("replaced viewer was not closed cleanly", frame.Header.OpCode, err)
	}
	if code, _ := ws.ParseCloseFrameData(frame.Payload); code != ws.StatusNormalClosure {
		t.Fatal("replaced viewer closed with", code)
	}
	if _, err := ws.ReadFrame(first); err == nil {
		t.Fatal("replaced viewer stayed open after its close frame")
	}
	mu.Lock()
	defer mu.Unlock()
	if peak != 1 {
		t.Fatal("target saw two viewer connections at once", peak)
	}
}
