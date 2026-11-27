package sshconn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"sshclient/internal/testkit/testserver"
)

func TestExecOverflowClosesSessionAndIsNotMaskedByExitStatus(t *testing.T) {
	for _, code := range []int{0, 3} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			fixture := testserver.NewWithStreamExec(t, func(_ context.Context, _ string, _ io.Reader, stdout, _ io.Writer) int {
				chunk := bytes.Repeat([]byte("x"), 64<<10)
				for written := 0; written < 12<<20; written += len(chunk) {
					if _, e := stdout.Write(chunk); e != nil {
						break
					}
				}
				return code
			})
			c, e := Dial(context.Background(), fixture.Profile())
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { _, e := c.Exec(ctx, "flood"); done <- e }()
			select {
			case e = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("Exec deadlocked on output beyond the limit")
			}
			if !errors.Is(e, errOutputLimit) {
				t.Fatal("overflow was not reported", e)
			}
			if !c.Alive() {
				t.Fatal("overflow closed the whole connection instead of its session")
			}
		})
	}
}

func TestAliveTurnsFalseWhenThePeerCloses(t *testing.T) {
	if (*Client)(nil).Alive() {
		t.Fatal("nil client reported alive")
	}
	fixture := testserver.New(t)
	c, e := Dial(context.Background(), fixture.Profile())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if !c.Alive() {
		t.Fatal("fresh connection reported dead")
	}
	fixture.Close()
	deadline := time.Now().Add(5 * time.Second)
	for c.Alive() {
		if time.Now().After(deadline) {
			t.Fatal("Alive stayed true after the peer closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type proxyCount struct {
	n      atomic.Int64
	closed atomic.Bool
}

func (c *proxyCount) Write(p []byte) (int, error) { c.n.Add(int64(len(p))); return len(p), nil }

// countingProxy forwards one SSH connection and counts server-to-client bytes.
func countingProxy(t *testing.T, target string) (string, *proxyCount) {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	count := &proxyCount{}
	go func() {
		client, e := l.Accept()
		l.Close()
		if e != nil {
			return
		}
		server, e := net.Dial("tcp", target)
		if e != nil {
			client.Close()
			return
		}
		go func() { io.Copy(server, client); server.Close() }()
		io.Copy(io.MultiWriter(client, count), server)
		client.Close()
		count.closed.Store(true)
	}()
	return l.Addr().String(), count
}

func TestFirstDownloadReadsTheSourceOnceAndHashesWhileStreaming(t *testing.T) {
	fixture := testserver.New(t)
	body := make([]byte, 4<<20)
	for i := range body {
		body[i] = byte(i * 7 % 251)
	}
	sum := sha256.Sum256(body)
	full := hex.EncodeToString(sum[:])
	local := filepath.Join(t.TempDir(), "source.bin")
	if e := os.WriteFile(local, body, 0600); e != nil {
		t.Fatal(e)
	}
	target := testserver.RemotePath(local)
	for _, cut := range []int64{0, 1<<20 + 3} {
		t.Run(strconv.FormatInt(cut, 10), func(t *testing.T) {
			// A fresh proxied connection per case counts only this download.
			addr, received := countingProxy(t, fixture.Listener.Addr().String())
			profile := fixture.Profile()
			host, port, _ := net.SplitHostPort(addr)
			profile.Host = host
			profile.Port, _ = strconv.Atoi(port)
			c, e := Dial(context.Background(), profile)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			before := received.n.Load()
			prefix := ""
			if cut > 0 {
				h := sha256.Sum256(body[:cut])
				prefix = hex.EncodeToString(h[:])
			}
			d, e := c.PrepareDownload(context.Background(), target, cut, prefix, "", false)
			if e != nil {
				t.Fatal(e)
			}
			defer d.Close()
			if d.Meta.Hash != "" || d.Meta.Size != int64(len(body)) || d.Meta.Offset != cut {
				t.Fatal("unexpected metadata before streaming", d.Meta)
			}
			var out bytes.Buffer
			if e = d.Copy(&out); e != nil {
				t.Fatal(e)
			}
			if !bytes.Equal(out.Bytes(), body[cut:]) || d.Meta.Hash != full {
				t.Fatal("streamed download content or hash differs", d.Meta)
			}
			d.Close()
			c.Close()
			deadline := time.Now().Add(5 * time.Second)
			for !received.closed.Load() && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			transferred := received.n.Load() - before
			if transferred < int64(len(body)-int(cut)) || transferred > int64(len(body))*5/4 {
				t.Fatalf("download moved %d bytes over SSH for a %d byte file", transferred, len(body))
			}
		})
	}
}

func TestStreamedDownloadRejectsASourceThatGrows(t *testing.T) {
	fixture := testserver.New(t)
	c, e := Dial(context.Background(), fixture.Profile())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	local := filepath.Join(t.TempDir(), "growing.bin")
	body := bytes.Repeat([]byte("grow"), 1024)
	if e = os.WriteFile(local, body, 0600); e != nil {
		t.Fatal(e)
	}
	d, e := c.PrepareDownload(context.Background(), testserver.RemotePath(local), 0, "", "", false)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	f, e := os.OpenFile(local, os.O_APPEND|os.O_WRONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	f.WriteString("more")
	f.Close()
	if e = d.Copy(io.Discard); e == nil || d.Meta.Hash != "" {
		t.Fatal("grown source produced a completed hash", d.Meta)
	}
}

// A frontend from before the version header takes the hash from the first
// reply only, so it must be known before streaming starts.
func TestHashFirstDownloadReportsTheHashBeforeStreaming(t *testing.T) {
	fixture := testserver.New(t)
	c, e := Dial(context.Background(), fixture.Profile())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	local := filepath.Join(t.TempDir(), "legacy.bin")
	body := bytes.Repeat([]byte("legacy"), 1024)
	if e = os.WriteFile(local, body, 0600); e != nil {
		t.Fatal(e)
	}
	d, e := c.PrepareDownload(context.Background(), testserver.RemotePath(local), 0, "", "", true)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	sum := sha256.Sum256(body)
	if d.Meta.Hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("hash before streaming = %q", d.Meta.Hash)
	}
	var got bytes.Buffer
	if e = d.Copy(&got); e != nil || !bytes.Equal(got.Bytes(), body) {
		t.Fatal("hash-first download did not stream the file", e)
	}
}

func TestTruncationKeepsWholeCharacters(t *testing.T) {
	for _, s := range []string{"中文中文", "aé", "😀😀"} {
		for limit := 0; limit <= len(s); limit++ {
			got := truncateUTF8(s, limit)
			if !utf8.ValidString(got) || len(got) > limit || len(got) < limit-3 {
				t.Fatalf("truncateUTF8(%q, %d) = %q", s, limit, got)
			}
		}
	}
}
