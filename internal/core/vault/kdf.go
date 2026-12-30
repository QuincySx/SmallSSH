package vault

import "golang.org/x/crypto/argon2"

const (
	kdfTime    uint32 = 3
	kdfMemory  uint32 = 64 * 1024
	kdfThreads uint8  = 1
	kdfKeyLen  uint32 = 32
)

func productionDerive(pass, salt []byte) []byte {
	return argon2.IDKey(pass, salt, kdfTime, kdfMemory, kdfThreads, kdfKeyLen)
}
