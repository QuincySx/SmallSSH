package desktop

import (
	"fmt"
	"syscall"
	"testing"

	"sshclient/internal/shared/monitor"
	"sshclient/internal/shared/sshdata"
)

func TestHostKeyMismatchIsRecognisedByValueNotText(t *testing.T) {
	wrapped := fmt.Errorf("连接失败: %w", sshdata.ErrHostKeyMismatch)
	if !isHostKeyMismatch(wrapped) {
		t.Fatal("wrapped sentinel was not recognised")
	}
	// The same words in an unrelated error must not unlock the key-replacement prompt.
	if isHostKeyMismatch(fmt.Errorf("%s", sshdata.ErrHostKeyMismatch.Error())) {
		t.Fatal("an error with the same text but not the sentinel offered a key replacement")
	}
	if got := connectionError(wrapped); got == wrapped.Error() {
		t.Fatalf("mismatch was not translated for the owner: %q", got)
	}
}

func TestFileMutationErrorClassifiesBySentinel(t *testing.T) {
	notEmpty := tr(nil, "目录不是空的")
	if got := fileMutationError(fmt.Errorf("%w: x", sshdata.ErrDirectoryNotEmpty)); got != notEmpty {
		t.Fatalf("local sentinel = %q", got)
	}
	if got := fileMutationError(syscall.ENOTEMPTY); got != notEmpty {
		t.Fatalf("ENOTEMPTY = %q", got)
	}
	if got := fileMutationError(fmt.Errorf("%w: sftp: failure", sshdata.ErrDirectoryNotRemovable)); got != tr(nil, "无法删除目录，请检查目录是否为空及权限") {
		t.Fatalf("remote sentinel = %q", got)
	}
	if got := fileMutationError(fmt.Errorf("directory not empty")); got != "directory not empty" {
		t.Fatalf("free text was reclassified: %q", got)
	}
}

func TestComposeUpdateBlockedByIncompleteContainerFlag(t *testing.T) {
	rows := []monitor.Container{{ID: "a"}}
	if !dockerContainersIncomplete(&monitor.DockerInfo{ContainersIncomplete: true, Note: "已被后续段覆盖"}) {
		t.Fatal("the flag did not mark the list incomplete")
	}
	if dockerContainersIncomplete(&monitor.DockerInfo{Note: "镜像清单读取不完整"}) {
		t.Fatal("an image note blocked a compose update")
	}
	if !dockerContainersIncomplete(&monitor.DockerInfo{Note: "只显示前 1024 项；清单已截断"}) {
		t.Fatal("legacy note from an older service was ignored")
	}
	if dockerContainersIncomplete(&monitor.DockerInfo{Note: "只显示前 1024 个镜像；镜像清单已截断"}) {
		t.Fatal("a truncated image list blocked a compose update")
	}
	if composeUpdateIssue(rows, &monitor.DockerInfo{ContainersIncomplete: true}) == "" {
		t.Fatal("compose update proceeded on an incomplete container list")
	}
}
