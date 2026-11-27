package systemauth

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestBoundedBufferAcceptsOutputUpToItsLimit(t *testing.T) {
	out := newBoundedBuffer(8)
	if _, err := io.Copy(out, strings.NewReader("12345678")); err != nil {
		t.Fatalf("copy at the limit: %v", err)
	}
	if string(out.Bytes()) != "12345678" {
		t.Fatalf("Bytes = %q", out.Bytes())
	}
	backing := out.Bytes()[:cap(out.Bytes())]
	out.Wipe()
	if !bytes.Equal(backing, make([]byte, 8)) {
		t.Fatalf("Wipe left %q", backing)
	}
}

func TestBoundedBufferFailsAsSoonAsOutputPassesTheLimit(t *testing.T) {
	out := newBoundedBuffer(8)
	if _, err := out.Write([]byte("123456789")); !errors.Is(err, errHelperOutputTooLarge) {
		t.Fatalf("Write over limit error = %v", err)
	}
	if len(out.Bytes()) != 0 {
		t.Fatalf("a rejected write was kept: %q", out.Bytes())
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	go func() {
		writer.Write([]byte("0123456789"))
		writer.Close()
	}()
	out = newBoundedBuffer(8)
	if _, err := io.Copy(out, reader); !errors.Is(err, errHelperOutputTooLarge) {
		t.Fatalf("pipe copy over limit error = %v", err)
	}
	if cap(out.Bytes()) != 8 {
		t.Fatalf("buffer grew to %d bytes", cap(out.Bytes()))
	}
}

func TestWipeClearsEveryByte(t *testing.T) {
	secret := []byte("synthetic secret material")
	wipe(secret)
	if !bytes.Equal(secret, make([]byte, len(secret))) {
		t.Fatalf("wipe left %q", secret)
	}
}
