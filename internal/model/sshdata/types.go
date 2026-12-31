// Package sshdata contains transport-neutral SSH metadata shared over local IPC.
package sshdata

import (
	"errors"
	"time"
)

var ErrUploadTargetExists = errors.New("远程同名文件已存在")

// ErrDirectoryNotEmpty is a local directory that still has entries.
var ErrDirectoryNotEmpty = errors.New("目录不是空的")

// ErrDirectoryNotRemovable is a remote directory the server refused to remove.
// SFTP v3 only reports a generic failure, so the cause (not empty, permission)
// is not distinguished.
var ErrDirectoryNotRemovable = errors.New("无法删除目录，请检查目录是否为空及权限")

// ErrHostKeyMismatch means the server presented a key other than the one the
// owner confirmed. It is the one connection failure the owner can resolve, by
// storing the new key, so every layer reports it as this value rather than as
// text to be matched.
var ErrHostKeyMismatch = errors.New("服务器主机指纹与已确认记录不一致，连接已拒绝")

type HostIdentity struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Algorithm   string `json:"algorithm"`
	Fingerprint string `json:"fingerprint"`
}

type KeyInfo struct {
	Algorithm   string `json:"algorithm"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
}

type File struct {
	Modified  time.Time `json:"modified"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	Directory bool      `json:"directory"`
	// Irregular marks symlinks, devices, pipes and sockets. Mode alone is not
	// enough: FileMode.String writes setuid/setgid/sticky in place of "-".
	Irregular bool   `json:"irregular,omitempty"`
	Mode      string `json:"mode"`
}

type TransferMeta struct {
	Size       int64  `json:"size"`
	Offset     int64  `json:"offset"`
	Hash       string `json:"hash"`
	PrefixHash string `json:"prefixHash"`
}

type RouteMeasurement struct {
	Relay           bool   `json:"relay"`
	Available       bool   `json:"available"`
	HandshakeMillis int64  `json:"handshakeMillis"`
	Error           string `json:"error,omitempty"`
}

// AuthChallenge carries an SSH keyboard-interactive (RFC 4256) challenge such
// as a TOTP/MFA verification code prompt from the server to the owner desktop.
// Answers are transient and must never be stored in the vault or audit logs.
type AuthChallenge struct {
	Host        string   `json:"host,omitempty"`
	Name        string   `json:"name,omitempty"`
	Instruction string   `json:"instruction,omitempty"`
	Questions   []string `json:"questions,omitempty"`
	Echos       []bool   `json:"echos,omitempty"`
}
