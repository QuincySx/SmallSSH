// Package testserver provides generated, loopback-only SSH fixtures for tests.
package testserver

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"sshclient/internal/core/accesspolicy"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/monitor"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type Server struct {
	Listener   net.Listener
	Host       ssh.Signer
	Key        ssh.Signer
	PrivateKey string
	password   string
	Auths      atomic.Int32
	Sizes      chan [2]uint32
	Started    chan struct{}
	Requests   chan string
	mu         sync.Mutex
	conns      []net.Conn
	closed     bool
	wg         sync.WaitGroup
	exec       func(string) (string, string, int)
	streamExec func(context.Context, string, io.Reader, io.Writer, io.Writer) int
}

func RemotePath(p string) string {
	p = filepath.ToSlash(p)
	if runtime.GOOS == "windows" {
		return "/" + p
	}
	return p
}
func LocalPath(p string) string {
	if runtime.GOOS == "windows" {
		return filepath.FromSlash(strings.TrimPrefix(p, "/"))
	}
	return p
}

func New(t testing.TB) *Server {
	return NewWithExec(t, nil)
}

func NewWithAdditionalHostKey(t testing.TB, key ssh.Signer) *Server {
	return newServer(t, nil, nil, serverOptions{additionalHostKey: key})
}

func NewWithPassword(t testing.TB, password string) *Server {
	return newServer(t, nil, nil, serverOptions{password: &password})
}

// NewWithExec supplies an isolated command fixture. The default server never
// runs arbitrary commands on the developer's computer.
func NewWithExec(t testing.TB, execute func(string) (string, string, int)) *Server {
	return newServer(t, execute, nil, serverOptions{})
}

func NewWithStreamExec(t testing.TB, execute func(context.Context, string, io.Reader, io.Writer, io.Writer) int) *Server {
	return newServer(t, nil, execute, serverOptions{})
}

// NewWithSessionGate can leave a channel-open request unanswered to model a
// server that stalls before an exec or SFTP session has been established.
func NewWithSessionGate(t testing.TB, accept func() bool) *Server {
	return newServer(t, nil, nil, serverOptions{sessionGate: accept})
}

func newServer(t testing.TB, execute func(string) (string, string, int), streamExec func(context.Context, string, io.Reader, io.Writer, io.Writer) int, options serverOptions) *Server {
	t.Helper()
	_, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	host, _ := ssh.NewSignerFromKey(priv)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(key)
	block, _ := ssh.MarshalPrivateKey(key, "")
	password := vault.ShortID()
	if options.password != nil {
		password = *options.password
	}
	s := &Server{Host: host, Key: signer, PrivateKey: string(pem.EncodeToMemory(block)), Sizes: make(chan [2]uint32, 64), Started: make(chan struct{}, 16), Requests: make(chan string, 64), password: password, exec: execute, streamExec: streamExec}
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		s.Auths.Add(1)
		if string(p) != s.password {
			return nil, io.EOF
		}
		return nil, nil
	}, PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		s.Auths.Add(1)
		expected := s.Key.PublicKey()
		if options.publicKey != nil {
			expected = options.publicKey
		}
		if string(k.Marshal()) != string(expected.Marshal()) {
			return nil, io.EOF
		}
		return nil, nil
	}}
	config.AddHostKey(host)
	if options.additionalHostKey != nil {
		config.AddHostKey(options.additionalHostKey)
	}
	s.Listener, e = net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	s.wg.Go(func() {
		for {
			raw, e := s.Listener.Accept()
			if e != nil {
				return
			}
			s.mu.Lock()
			if s.closed {
				s.mu.Unlock()
				raw.Close()
				return
			}
			s.conns = append(s.conns, raw)
			s.mu.Unlock()
			s.wg.Go(func() {
				defer raw.Close()
				conn, chans, req, e := ssh.NewServerConn(raw, config)
				if e != nil {
					return
				}
				defer conn.Close()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				s.wg.Go(func() { conn.Wait(); cancel() })
				s.wg.Go(func() { s.handleRequests(ctx, conn, req, options) })
				for ch := range chans {
					if options.forwarding && ch.ChannelType() == "direct-tcpip" {
						s.wg.Go(func() { s.directForward(ctx, ch) })
						continue
					}
					if ch.ChannelType() != "session" {
						ch.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					if options.sessionGate != nil && !options.sessionGate() {
						continue
					}
					c, r, e := ch.Accept()
					if e != nil {
						continue
					}
					s.wg.Go(func() { s.session(c, r) })
				}
			})
		}
	})
	t.Cleanup(s.Close)
	return s
}
func (s *Server) Close() {
	s.Listener.Close()
	s.mu.Lock()
	s.closed = true
	for _, c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}
func (s *Server) Profile() vault.Profile {
	host, port, _ := net.SplitHostPort(s.Listener.Addr().String())
	n, _ := strconv.Atoi(port)
	return vault.Profile{Policy: accesspolicy.Policy{Unrestricted: true}, ID: "fixture", Name: "Local test fixture", Host: host, Port: n, User: "fixture", Fingerprint: ssh.FingerprintSHA256(s.Host.PublicKey()), Auth: "password", Password: s.password}
}
func (s *Server) session(c ssh.Channel, requests <-chan *ssh.Request) {
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shell := false
	for r := range requests {
		switch r.Type {
		case "exec":
			var q struct{ Command string }
			ssh.Unmarshal(r.Payload, &q)
			r.Reply(true, nil)
			s.notifyStarted()
			if s.streamExec != nil {
				s.wg.Go(func() {
					code := s.streamExec(ctx, q.Command, c, c, c.Stderr())
					c.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
					c.Close()
				})
				continue
			}
			if s.exec != nil {
				out, stderr, code := s.exec(q.Command)
				io.WriteString(c, out)
				io.WriteString(c.Stderr(), stderr)
				c.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
				return
			}
			if q.Command == "block" {
				io.Copy(io.Discard, c)
				return
			}
			if q.Command == monitor.PlatformProbe {
				// The default fixture exposes Linux telemetry only on Linux.
				// Other hosts model an unsupported POSIX server; Windows samplers
				// have dedicated NewWithExec fixtures with synthetic CIM output.
				platform := "Darwin"
				if runtime.GOOS == "linux" {
					platform = "Linux"
				}
				io.WriteString(c, "@@PROBE %OS% "+platform+"\n")
				c.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
				return
			}
			if (q.Command == monitor.Command || q.Command == monitor.InventoryCommand) && runtime.GOOS == "linux" {
				cmd := exec.Command("sh", "-c", q.Command)
				cmd.Stdout = c
				cmd.Stderr = c.Stderr()
				err := cmd.Run()
				code := uint32(0)
				if err != nil {
					code = 1
				}
				c.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{code}))
				return
			}
			if q.Command == monitor.Command || q.Command == monitor.InventoryCommand {
				io.WriteString(c.Stderr(), "Linux /proc is required\n")
				c.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{69}))
				return
			}
			io.WriteString(c, "fixture stdout: "+q.Command)
			io.WriteString(c.Stderr(), "fixture stderr")
			code := uint32(0)
			if q.Command == "exit7" {
				code = 7
			}
			c.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{code}))
			return
		case "subsystem":
			var q struct{ Name string }
			ssh.Unmarshal(r.Payload, &q)
			if q.Name != "sftp" {
				r.Reply(false, nil)
				continue
			}
			r.Reply(true, nil)
			server, e := sftp.NewServer(c)
			if e != nil {
				return
			}
			server.Serve()
			server.Close()
			return
		case "pty-req":
			var q struct {
				Term                      string
				Cols, Rows, Width, Height uint32
				Modes                     string
			}
			ssh.Unmarshal(r.Payload, &q)
			s.notifySize(q.Cols, q.Rows)
			r.Reply(true, nil)
		case "window-change":
			var q struct{ Cols, Rows, Width, Height uint32 }
			ssh.Unmarshal(r.Payload, &q)
			s.notifySize(q.Cols, q.Rows)
		case "shell":
			// One shell per channel, as sshd allows: concurrent readers of a
			// channel are not all woken when it closes.
			if shell {
				r.Reply(false, nil)
				continue
			}
			shell = true
			r.Reply(true, nil)
			s.notifyStarted()
			s.wg.Go(func() { io.Copy(c, c); c.Close() })
		default:
			r.Reply(false, nil)
		}
	}
}

// Observation channels are buffered and never block a session: a test that
// stops reading them must not stall the client or Close.
func (s *Server) notifySize(cols, rows uint32) {
	select {
	case s.Sizes <- [2]uint32{cols, rows}:
	default:
	}
}
func (s *Server) notifyStarted() {
	select {
	case s.Started <- struct{}{}:
	default:
	}
}
