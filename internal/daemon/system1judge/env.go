package system1judge

import (
	"os"
	"strings"
)

// ConfigFromEnv reads the explicit-opt-in local System 1 settings.
// Empty / unset variables leave the adapter disabled (default).
//
//	SMALLSSH_SYSTEM1_ENABLED=1
//	SMALLSSH_SYSTEM1_MODEL=/absolute/path/model.gguf
//	SMALLSSH_SYSTEM1_SHA256=<hex>
//	SMALLSSH_SYSTEM1_PROTOCOL=system1/v1   # optional
//	SMALLSSH_SYSTEM1_LLAMA_SERVER=/path/to/llama-server  # optional
func ConfigFromEnv() Config {
	enabled := strings.TrimSpace(os.Getenv("SMALLSSH_SYSTEM1_ENABLED"))
	if enabled != "1" && !strings.EqualFold(enabled, "true") && !strings.EqualFold(enabled, "yes") {
		return Config{}
	}
	return Config{
		Enabled:         true,
		ModelPath:       strings.TrimSpace(os.Getenv("SMALLSSH_SYSTEM1_MODEL")),
		ExpectedSHA256:  strings.TrimSpace(os.Getenv("SMALLSSH_SYSTEM1_SHA256")),
		ProtocolVersion: strings.TrimSpace(os.Getenv("SMALLSSH_SYSTEM1_PROTOCOL")),
	}.Normalized()
}
