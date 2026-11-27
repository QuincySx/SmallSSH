//go:build darwin

package systemauth

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// os/exec copies a helper's stdout with io.Copy; the reply must land directly in
// the wipeable buffer, and an oversized reply must be drained and flagged.
func TestBoundedOutputReadsWithoutStagingAndDrainsOverflow(t *testing.T) {
	var _ io.ReaderFrom = (*boundedOutput)(nil)
	small := newBoundedOutput(8)
	if _, err := io.Copy(small, iotest.OneByteReader(strings.NewReader("secret"))); err != nil {
		t.Fatal(err)
	}
	if string(small.data) != "secret" || small.overflow {
		t.Fatalf("data = %q overflow = %v", small.data, small.overflow)
	}
	big := newBoundedOutput(4)
	source := bytes.NewReader(bytes.Repeat([]byte("k"), 4096))
	n, err := io.Copy(big, struct{ io.Reader }{source})
	if err != nil || n != 4096 || source.Len() != 0 {
		t.Fatalf("copied %d, left %d, err %v", n, source.Len(), err)
	}
	if !big.overflow || string(big.data) != "kkkk" {
		t.Fatalf("data = %q overflow = %v", big.data, big.overflow)
	}
	big.wipe()
	if !bytes.Equal(big.data, make([]byte, 4)) {
		t.Fatal("wipe left data behind")
	}
}

// A fat header whose slice points back at the header itself must be refused,
// not followed into the same header again.
func TestMachOSliceRefusesSelfReferencingFatHeader(t *testing.T) {
	const cpu = 0x0100000c
	data := make([]byte, 64)
	binary.BigEndian.PutUint32(data, fatMagic)
	binary.BigEndian.PutUint32(data[4:], 1)
	binary.BigEndian.PutUint32(data[8:], cpu)
	binary.BigEndian.PutUint32(data[16:], 0)
	binary.BigEndian.PutUint32(data[20:], uint32(len(data)))
	if _, err := machOSlice(data, cpu); err == nil {
		t.Fatal("self-referencing fat header accepted")
	}
	thin := make([]byte, 32)
	binary.LittleEndian.PutUint32(thin, machMagic64)
	binary.LittleEndian.PutUint32(thin[4:], cpu)
	fat := append(make([]byte, 28), thin...)
	binary.BigEndian.PutUint32(fat, fatMagic)
	binary.BigEndian.PutUint32(fat[4:], 1)
	binary.BigEndian.PutUint32(fat[8:], cpu)
	binary.BigEndian.PutUint32(fat[16:], 28)
	binary.BigEndian.PutUint32(fat[20:], uint32(len(thin)))
	if got, err := machOSlice(fat, cpu); err != nil || !bytes.Equal(got, thin) {
		t.Fatal("valid fat slice refused", err)
	}
}
