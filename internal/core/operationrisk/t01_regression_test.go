package operationrisk

import "testing"

var writeKinds = []string{"put", "put-resume", "replace", "mkdir", "remove", "rename", "chmod", "file-attributes"}

// Relative and unclean names resolve against a remote directory this lexical
// check cannot see, so a guarded session must treat them as high risk.
func TestNonCanonicalWriteTargetsAreHighRisk(t *testing.T) {
	for _, target := range []string{
		"", ".ssh/authorized_keys", "../../etc/cron.d/x", "./srv/value", "srv/value",
		"/srv/../etc/passwd", "/srv/project/", "/srv//project", "/srv/./project",
		"/srv/project\x00", "/srv/project\nvalue", "/srv/project\rvalue", "/srv/\x1bvalue", "/srv/\x7fvalue",
	} {
		for _, kind := range writeKinds {
			if got := Assess(kind, "", target, "/srv/destination"); got.Level != High || got.Reason == "" {
				t.Fatalf("%s %q: %+v", kind, target, got)
			}
		}
		if got := Assess("rename", "", "/srv/source", target); got.Level != High {
			t.Fatalf("rename destination %q: %+v", target, got)
		}
		if got := Assess("put", "", "/srv/source", target); target != "" && got.Level != High {
			t.Fatalf("put with destination %q: %+v", target, got)
		}
		if ReviewOptionalMutation("put", target, "") || ReviewOptionalMutation("rename", "/srv/source", target) {
			t.Fatalf("non-canonical %q skipped medium review", target)
		}
	}
	for _, kind := range writeKinds {
		if got := Assess(kind, "", "/srv/project/value", "/srv/project/other"); got.Level != Medium {
			t.Fatalf("%s canonical target: %+v", kind, got)
		}
	}
	if got := Assess("put", "", "/srv/project/value", ""); got.Level != Medium {
		t.Fatalf("put without destination: %+v", got)
	}
	if got := Assess("rename", "", "/srv/project/value", ""); got.Level != High {
		t.Fatalf("rename without destination: %+v", got)
	}
}

func TestCommandGuardCoversRecursiveKillAndTraversalSpellings(t *testing.T) {
	for command, want := range map[string]string{
		"chmod --recursive 777 /etc":          "递归修改系统路径权限",
		"chown --recursive nobody /usr/local": "递归修改系统路径权限",
		"chgrp --recursive staff /home":       "递归修改系统路径权限",
		"rm --recursive --force /":            "删除根目录或系统目录",
		"kill -KILL 1":                        "结束 PID 1 或全部进程",
		"kill -SIGKILL -1":                    "结束 PID 1 或全部进程",
		"kill -s 9 1":                         "结束 PID 1 或全部进程",
		"kill -s KILL -1":                     "结束 PID 1 或全部进程",
		"kill --signal=KILL -- -1":            "结束 PID 1 或全部进程",
		"kill -n 9 1":                         "结束 PID 1 或全部进程",
		"pkill sshd":                          "停止 SSH 服务",
		"pkill -9 sshd":                       "停止 SSH 服务",
		"pkill -f /usr/sbin/sshd":             "停止 SSH 服务",
		"killall -9 sshd;":                    "停止 SSH 服务",
		"kill -9 $(pidof sshd)":               "停止 SSH 服务",
		"kill $(pgrep -x sshd)":               "停止 SSH 服务",
		"systemctl kill sshd":                 "停止 SSH 服务",
		"rm -rf /srv/../etc":                  "删除根目录或系统目录",
		"rm -rf /srv/app/../../usr/lib":       "删除根目录或系统目录",
		"rm -rf /../etc":                      "删除根目录或系统目录",
		"mv /tmp/x /srv/../etc/passwd":        "移动系统关键路径",
		"echo x > /srv/../etc/cron.d/job":     "覆盖系统关键文件",
		"chmod -R 777 /srv/..":                "递归修改系统路径权限",
		"rm -rf ../../etc":                    "通过 .. 改变未知位置的文件",
		"rm -rf ..":                           "通过 .. 改变未知位置的文件",
		"mv data ../../etc/cron.d/x":          "通过 .. 改变未知位置的文件",
		"chown -R nobody app/../../..":        "通过 .. 改变未知位置的文件",
		"find ../.. -name '*.conf' -delete":   "通过 .. 改变未知位置的文件",
	} {
		if got := DestructiveCommand(command); got != want {
			t.Fatalf("%q matched %q, want %q", command, got, want)
		}
		if got := Assess("exec", command, "", ""); got.Level != High {
			t.Fatalf("%q assessed %+v", command, got)
		}
	}
	for _, command := range []string{
		"kill -9 1234", "kill -1 1234", "kill -s HUP 1234", "pkill -f ssh-agent", "pkill nginx", "killall node",
		"rm -rf /srv/app/../cache", "rm file..bak", "mv /srv/a.. /srv/b", "chmod --recursive 755 /srv/app",
		"systemctl restart sshd", "ssh-keygen -l -f /srv/key.pub",
	} {
		if reason := DestructiveCommand(command); reason != "" {
			t.Fatalf("ordinary command %q matched %q", command, reason)
		}
	}
}
