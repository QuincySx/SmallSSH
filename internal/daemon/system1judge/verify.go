package system1judge

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
)

// maxModelBytes bounds a System 1 GGUF (Gemma 3 270M Q4 target ≤220 MB).
const maxModelBytes = 512 << 20

// VerifyModelSHA256 streams path and compares the digest to wantHex (case-insensitive).
// Symlinks are rejected; size must be a positive regular file within maxModelBytes.
func VerifyModelSHA256(path, wantHex string) error {
	return verifyModelSHA256(context.Background(), path, wantHex)
}

func verifyModelSHA256(ctx context.Context, path, wantHex string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	wantHex = strings.ToLower(strings.TrimSpace(wantHex))
	if wantHex == "" {
		return fmt.Errorf("%w: empty expected digest", ErrIntegrity)
	}
	want, err := hex.DecodeString(wantHex)
	if err != nil || len(want) != sha256.Size {
		return fmt.Errorf("%w: invalid expected digest", ErrIntegrity)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrIntegrity, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: symbolic links are not allowed", ErrIntegrity)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: not a regular file", ErrIntegrity)
	}
	if info.Size() <= 0 || info.Size() > maxModelBytes {
		return fmt.Errorf("%w: size %d outside allowed range", ErrIntegrity, info.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrIntegrity, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrIntegrity, err)
	}
	if !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > maxModelBytes {
		return fmt.Errorf("%w: opened file failed regular-size checks", ErrIntegrity)
	}
	h := sha256.New()
	written, err := io.Copy(h, io.LimitReader(modelReader{ctx, f}, maxModelBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %v", ErrIntegrity, err)
	}
	if written > maxModelBytes {
		return fmt.Errorf("%w: file exceeds size limit while hashing", ErrIntegrity)
	}
	got := h.Sum(nil)
	if subtle.ConstantTimeCompare(got, want) == 1 {
		return nil
	}
	return fmt.Errorf("%w: digest mismatch (got %s)", ErrIntegrity, hex.EncodeToString(got))
}

type modelReader struct {
	ctx context.Context
	io.Reader
}

func (r modelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
