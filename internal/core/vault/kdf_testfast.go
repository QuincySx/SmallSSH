//go:build test_fast_kdf

package vault

import (
	"testing"

	"golang.org/x/crypto/argon2"
)

func init() {
	if !testing.Testing() {
		panic("test_fast_kdf build tag is restricted to go test binaries")
	}
}

var derive = func(pass, salt []byte) []byte {
	return argon2.IDKey(pass, salt, 1, 64, 1, kdfKeyLen)
}
