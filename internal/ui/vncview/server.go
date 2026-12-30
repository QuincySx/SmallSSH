// Package vncview serves the bundled noVNC client and bridges its WebSocket to
// one native-selected VNC destination or a verified loopback SSH tunnel.
// It never opens an SSH connection itself.
package vncview

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/sagernet/ws"
	"github.com/sagernet/ws/wsutil"
	"sshclient/internal/model/connectcfg"
)

//go:embed web
var assets embed.FS

// grantCookie binds the private endpoints to the page that loaded first. Its
// path is the session's secret prefix, so concurrent viewers never collide.
const grantCookie = "smallssh_vnc"

var errViewerReplaced = errors.New("viewer replaced by a newer connection")

const viewerDrainTimeout = 250 * time.Millisecond

// Session is private to one viewer. Close releases its listener and every
// upgraded connection, including idle WebSockets that HTTP shutdown omits.
type Session struct {
	credentials               Credentials
	credentialsServed         bool
	saveCredentials           func(context.Context, Credentials) error
	fullscreen                func(context.Context) error
	clipboard                 func(context.Context, bool, string) (string, error)
	url, host, prefix, origin string
	grant                     string
	grantIssued               bool
	viewOnly                  bool
	server                    *http.Server
	ctx                       context.Context
	cancel                    context.CancelFunc
	mu                        sync.Mutex
	connections               map[net.Conn]bool
	closed                    bool
	viewer                    *viewerBridge
}

// viewerBridge is the single WebSocket bridge allowed to reach the target.
// done closes only after its target connection has been released.
type viewerBridge struct {
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// Start accepts only the concrete loopback address returned by the SSH daemon.
// No HTTP parameter can select a destination, and no credential is in the URL.
func Start(parent context.Context, tunnel, name string, viewOnly bool) (*Session, error) {
	address, err := netip.ParseAddrPort(tunnel)
	if err != nil || !address.Addr().IsLoopback() || address.Port() == 0 {
		return nil, errors.New("VNC requires an allocated loopback SSH tunnel")
	}
	return start(parent, address.String(), name, viewOnly, true)
}

// StartDirect connects only to the target chosen by the native frontend. HTTP
// requests cannot change this destination, including after a reconnect.
func StartDirect(parent context.Context, target, name string, viewOnly bool) (*Session, error) {
	if err := connectcfg.Address(target, false); err != nil {
		return nil, err
	}
	return start(parent, target, name, viewOnly, false)
}

func start(parent context.Context, target, name string, viewOnly, viaSSH bool) (*Session, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	secrets := make([]byte, 64)
	if _, err = rand.Read(secrets); err != nil {
		listener.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	s := &Session{host: listener.Addr().String(), prefix: "/" + hex.EncodeToString(secrets[:32]) + "/", grant: hex.EncodeToString(secrets[32:]), viewOnly: viewOnly, ctx: ctx, cancel: cancel, connections: make(map[net.Conn]bool)}
	s.origin = "http://" + s.host
	s.url = s.origin + s.prefix
	files, _ := fs.Sub(assets, "web")
	fileServer := http.StripPrefix(s.prefix, http.FileServer(http.FS(files)))
	s.server = &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	s.server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resource, ok := s.resource(r.URL.Path)
		credentialPost := (resource == "credentials" || resource == "fullscreen" || resource == "clipboard") && r.Method == http.MethodPost
		if r.Host != s.host || !ok || (r.Method != http.MethodGet && !credentialPost) || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != s.origin) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self' ws://"+s.host+"; worker-src 'self' blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		switch resource {
		case "clipboard", "fullscreen", "credentials", "socket":
			if r.Header.Get("Origin") != s.origin {
				http.Error(w, "origin denied", http.StatusForbidden)
				return
			}
			if !s.authorize(w, r) {
				http.Error(w, "viewer page required", http.StatusUnauthorized)
				return
			}
		}
		switch resource {
		case "":
			s.issueGrant(w)
			fileServer.ServeHTTP(w, r)
		case "clipboard":
			s.handleClipboard(w, r)
		case "fullscreen":
			s.toggleFullscreen(w, r)
		case "credentials":
			s.storeCredentials(w, r)
		case "socket":
			s.bridge(w, r, target)
		case "config.json":
			if !s.authorize(w, r) {
				http.Error(w, "viewer page required", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(struct {
				Credentials Credentials `json:"credentials"`
				Name        string      `json:"name"`
				ViewOnly    bool        `json:"viewOnly"`
				ViaSSH      bool        `json:"viaSSH"`
			}{s.takeCredentials(), name, viewOnly, viaSSH})
		default:
			fileServer.ServeHTTP(w, r)
		}
	})
	context.AfterFunc(ctx, func() { s.Close() })
	go func() {
		_ = s.server.Serve(listener)
		s.Close()
	}()
	return s, nil
}

func (s *Session) URL() string { return s.url }

// resource strips the secret prefix, compared in constant time. Its length is
// fixed and public, so only a mismatching length may return early.
func (s *Session) resource(path string) (string, bool) {
	if len(path) < len(s.prefix) || subtle.ConstantTimeCompare([]byte(path[:len(s.prefix)]), []byte(s.prefix)) != 1 {
		return "", false
	}
	return path[len(s.prefix):], true
}

func (s *Session) granted(r *http.Request) bool {
	s.mu.Lock()
	grant, issued := s.grant, s.grantIssued && !s.closed
	s.mu.Unlock()
	if !issued {
		return false
	}
	valid := 0
	for _, cookie := range r.Cookies() {
		if cookie.Name == grantCookie {
			valid |= subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(grant))
		}
	}
	return valid == 1
}

// authorize admits the holder of the grant. Until a page has loaded, the first
// caller claims the grant, exactly as the first document request would.
func (s *Session) authorize(w http.ResponseWriter, r *http.Request) bool {
	return s.granted(r) || s.issueGrant(w)
}

// issueGrant hands the page cookie to the first request only. Knowing the URL
// after the page loaded reaches static files, not the viewer.
func (s *Session) issueGrant(w http.ResponseWriter) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grantIssued || s.closed {
		return false
	}
	s.grantIssued = true
	http.SetCookie(w, &http.Cookie{Name: grantCookie, Value: s.grant, Path: s.prefix, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	return true
}

// requestContext ends with the HTTP request or the viewer, whichever is first.
func (s *Session) requestContext(r *http.Request) (context.Context, context.CancelCauseFunc) {
	ctx, cancel := context.WithCancelCause(r.Context())
	stop := context.AfterFunc(s.ctx, func() { cancel(context.Canceled) })
	return ctx, func(cause error) {
		stop()
		cancel(cause)
	}
}

func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.credentials, s.saveCredentials, s.fullscreen, s.clipboard, s.grant = Credentials{}, nil, nil, nil, ""
	connections := make([]net.Conn, 0, len(s.connections))
	for conn := range s.connections {
		connections = append(connections, conn)
	}
	s.mu.Unlock()
	s.cancel()
	_ = s.server.Close()
	for _, conn := range connections {
		_ = conn.Close()
	}
}

func (s *Session) track(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		conn.Close()
		return false
	}
	s.connections[conn] = true
	return true
}

func (s *Session) release(conn net.Conn) {
	conn.Close()
	s.mu.Lock()
	delete(s.connections, conn)
	s.mu.Unlock()
}

// bridge lets a reconnect replace the earlier viewer. Before dialing again,
// give the target a bounded opportunity to finish its previous connection.
func (s *Session) bridge(w http.ResponseWriter, r *http.Request, target string) {
	ctx, cancel := s.requestContext(r)
	defer cancel(context.Canceled)
	current := &viewerBridge{cancel: cancel, done: make(chan struct{})}
	defer close(current.done)
	s.mu.Lock()
	previous := s.viewer
	s.viewer = current
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.viewer == current {
			s.viewer = nil
		}
		s.mu.Unlock()
	}()
	if previous != nil {
		previous.cancel(errViewerReplaced)
		<-previous.done
	}
	if ctx.Err() != nil {
		http.Error(w, "viewer closed", http.StatusGone)
		return
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	tcp, err := dialer.DialContext(ctx, "tcp", target)
	if err != nil {
		http.Error(w, "SSH tunnel unavailable", http.StatusBadGateway)
		return
	}
	if !s.track(tcp) {
		return
	}
	defer s.release(tcp)
	// The upgrade writes its own response; carry a grant claimed by this request.
	upgrader := ws.HTTPUpgrader{}
	if cookies := w.Header().Values("Set-Cookie"); len(cookies) != 0 {
		upgrader.Header = http.Header{"Set-Cookie": cookies}
	}
	socket, buffered, _, err := upgrader.Upgrade(r, w)
	if err != nil {
		return
	}
	if !s.track(socket) {
		return
	}
	defer s.release(socket)
	_ = socket.SetDeadline(time.Time{})
	var writeMu sync.Mutex
	writeFrame := func(op ws.OpCode, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if op == ws.OpBinary && ctx.Err() != nil {
			return nil // Discard trailing target data after the viewer was replaced.
		}
		return wsutil.WriteServerMessage(socket, op, payload)
	}
	stop := context.AfterFunc(ctx, func() {
		if errors.Is(context.Cause(ctx), errViewerReplaced) {
			// The deadline also unblocks a frame write stuck on a stalled page.
			_ = socket.SetWriteDeadline(time.Now().Add(time.Second))
			_ = writeFrame(ws.OpClose, ws.NewCloseFrameBody(ws.StatusNormalClosure, "viewer replaced"))
			_ = tcp.SetWriteDeadline(time.Now())
		} else {
			tcp.Close()
		}
		socket.Close()
	})
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer socket.Close()
		buffer := make([]byte, 32<<10)
		for {
			n, err := tcp.Read(buffer)
			if n > 0 {
				if err := writeFrame(ws.OpBinary, buffer[:n]); err != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() {
		socket.Close()
		// A local Close can return before the target sees EOF. On takeover,
		// half-close and let the existing reader wait for the peer's FIN.
		// Session.Close still force-closes both tracked connections.
		if conn, ok := tcp.(*net.TCPConn); ok && errors.Is(context.Cause(ctx), errViewerReplaced) &&
			conn.SetReadDeadline(time.Now().Add(viewerDrainTimeout)) == nil && conn.CloseWrite() == nil {
			<-done
			return
		}
		tcp.Close()
		<-done
	}()
	reader := wsutil.Reader{Source: buffered, State: ws.StateServerSide, MaxFrameSize: 1 << 20}
	reader.OnIntermediate = func(header ws.Header, payload io.Reader) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return (wsutil.ControlHandler{Src: payload, Dst: socket, State: ws.StateServerSide, DisableSrcCiphering: true}).Handle(header)
	}
	for {
		header, err := reader.NextFrame()
		if err != nil {
			return
		}
		if header.OpCode.IsControl() {
			if err := reader.OnIntermediate(header, &reader); err != nil {
				return
			}
			continue
		}
		if header.OpCode != ws.OpBinary {
			return
		}
		if _, err := io.Copy(tcp, &reader); err != nil {
			return
		}
	}
}
