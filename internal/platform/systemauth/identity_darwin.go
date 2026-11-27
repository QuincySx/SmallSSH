//go:build darwin

package systemauth

import (
	"os"
	"path/filepath"
	"runtime"
)

var identityComponent = nativeComponent{
	hashKey: "darwin/" + runtime.GOARCH + "/identity", identifier: identityIdentifier,
	file:    filepath.Join("SmallSSHIdentityAgent.app", "Contents", "MacOS", "SmallSSHIdentityAgent"),
	bundle:  "SmallSSHIdentityAgent.app",
	unbuilt: "请先构建原生 SSH 密钥代理", mismatch: "原生 SSH 密钥代理缺失或校验不匹配",
}

// IdentityAgentPath locates only the build-pinned native SSH signer. This is
// distinct from the device key used to unlock the encrypted connection vault.
// A release host also accepts the agent bundle sealed by its own team.
func IdentityAgentPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	agent, err := locateNative(exe, hashes, identityComponent)
	if err != nil {
		return "", err
	}
	return agent.path, nil
}

// IdentityAgent locates the agent like IdentityAgentPath and also returns the
// check for the process started from it. The file can be swapped between the
// static check and exec; only the running process's signature closes that gap.
func IdentityAgent() (string, func(pid int) error, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	agent, err := locateNative(exe, hashes, identityComponent)
	if err != nil {
		return "", nil, err
	}
	return agent.path, func(pid int) error { return checkProcess(pid, agent.requirement) }, nil
}
