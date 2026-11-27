package protocol

import (
	"errors"

	"sshclient/internal/shared/sshdata"
)

const (
	ErrorUploadTargetExists    = "upload_target_exists"
	ErrorHostKeyMismatch       = "host_key_mismatch"
	ErrorDirectoryNotRemovable = "directory_not_removable"
	ErrorUnsupportedVersion    = "unsupported_protocol_version"
)

// ErrUnsupportedVersion is the broker's refusal of a request from a newer
// protocol revision than it implements.
var ErrUnsupportedVersion = errors.New("本地协议版本高于后台服务支持的版本，请先更新后台服务")

// Supports reports whether a request stamped with version can be served.
func Supports(version int) bool { return version >= 0 && version <= Version }

// sentinelCodes pairs the failures a caller must recognise with their wire
// codes. The sender maps an error to its code and the receiver maps the code
// back to the same error value, so neither side matches on message text.
var sentinelCodes = []struct {
	code string
	err  error
}{
	{ErrorUploadTargetExists, sshdata.ErrUploadTargetExists},
	{ErrorHostKeyMismatch, sshdata.ErrHostKeyMismatch},
	{ErrorDirectoryNotRemovable, sshdata.ErrDirectoryNotRemovable},
	{ErrorUnsupportedVersion, ErrUnsupportedVersion},
}

// ErrorCodeFor returns the wire code of err, or "" when err is not one of the
// recognised failures.
func ErrorCodeFor(err error) string {
	for _, entry := range sentinelCodes {
		if errors.Is(err, entry.err) {
			return entry.code
		}
	}
	return ""
}

// ErrorForCode returns the error value a code stands for, or nil when the code
// is not a recognised failure.
func ErrorForCode(code string) error {
	for _, entry := range sentinelCodes {
		if entry.code == code {
			return entry.err
		}
	}
	return nil
}
