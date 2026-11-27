package main

import (
	"context"
	"strings"
	"testing"
)

// Handlers that reject their arguments must do so before touching the broker,
// the terminal or the vault, with the same exit codes run() always returned.
func TestCommandHandlersArgumentErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler func(commandEnv) (int, error)
		args    []string
		code    int
		want    string
	}{
		{"biometric", cmdBiometric, []string{"biometric"}, 2, "系统验证改在桌面端"},
		{"probe", cmdProbe, []string{"probe"}, 2, "用法: smallssh probe"},
		{"host", cmdHost, []string{"host"}, 2, "用法: smallssh host add"},
		{"transfer", cmdTransfer, []string{"transfer"}, 2, "用法: smallssh transfer list"},
		{"get", cmdGetPut, []string{"get", "id"}, 2, "用法: smallssh get"},
		{"approve", cmdDecide, []string{"approve"}, 2, "请提供完整授权 ID"},
		{"missing host id", cmdRemoteOperation, []string{"shell"}, 2, "缺少连接 ID"},
		{"exec usage", cmdRemoteOperation, []string{"exec", "id", "a", "b"}, 2, "用法: smallssh exec"},
		{"shell usage", cmdRemoteOperation, []string{"shell", "id", "x"}, 2, "用法: smallssh shell"},
		{"ls usage", cmdRemoteOperation, []string{"ls", "id"}, 2, "用法: smallssh ls"},
		{"replace usage", cmdRemoteOperation, []string{"replace", "id"}, 2, "用法: smallssh replace"},
		{"unknown", cmdRemoteOperation, []string{"nope", "id"}, 2, "未知命令"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, err := tt.handler(commandEnv{ctx: context.Background(), dir: t.TempDir(), label: "CLI", args: tt.args})
			if code != tt.code || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got (%d, %v), want (%d, error containing %q)", code, err, tt.code, tt.want)
			}
		})
	}
}

func TestOpenReplaceSourceRejectsNonRegularFile(t *testing.T) {
	if f, _, err := openReplaceSource(t.TempDir()); err == nil || f != nil {
		t.Fatalf("directory accepted: %v %v", f, err)
	}
}
