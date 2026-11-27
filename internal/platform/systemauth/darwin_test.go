//go:build darwin

package systemauth

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const helperProcessEnv = "SYSTEMAUTH_TEST_HELPER_PROCESS"

// TestHelperProcess stands in for a native helper: it waits for its input to
// close, like biometric-helper waiting for its request.
func TestHelperProcess(t *testing.T) {
	if os.Getenv(helperProcessEnv) != "1" {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func selfCodeDirectoryHashes(t *testing.T) [][]byte {
	t.Helper()
	hashes, err := fileCodeDirectoryHashes(signedFixture(t), runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	return hashes
}

func TestCodeDirectoryHashesMatchTheKernelsView(t *testing.T) {
	file := selfCodeDirectoryHashes(t)
	api, err := loadSecurity()
	if err != nil {
		t.Fatal(err)
	}
	var self uintptr
	if status := api.copySelf(0, &self); status != 0 {
		t.Fatal("SecCodeCopySelf", status)
	}
	defer api.release(self)
	info, err := api.signingInformation(self)
	if err != nil {
		t.Fatal(err)
	}
	defer api.release(info)
	running := api.cdhashes(info)
	if len(running) == 0 || !(nativeCode{cdhashes: file}).matches(running) {
		t.Fatal("cdhash parsed from the file differs from the running code", file, running)
	}
	// The image check reads the signature mapped for the loaded code.
	code := nativeCode{cdhashes: file}
	if err := code.matchesImage(reflect.ValueOf(TestHelperProcess).Pointer()); err != nil {
		t.Fatal("mapped signature of the test binary not recognised", err)
	}
	if err := (nativeCode{cdhashes: [][]byte{make([]byte, 20)}}).matchesImage(reflect.ValueOf(TestHelperProcess).Pointer()); err == nil {
		t.Fatal("loaded image accepted for a different signature")
	}
}

func TestUniversalFilesUseTheSliceOfThisArchitecture(t *testing.T) {
	thin := signedFixture(t)
	want := selfCodeDirectoryHashes(t)
	const offset = 1 << 14
	other := uint32(0x01000007)
	if cpuType(runtime.GOARCH) == other {
		other = 0x0100000c
	}
	universal := make([]byte, offset, offset+len(thin))
	binary.BigEndian.PutUint32(universal, fatMagic)
	binary.BigEndian.PutUint32(universal[4:], 2)
	for i, cpu := range []uint32{other, cpuType(runtime.GOARCH)} {
		entry := universal[8+20*i:]
		binary.BigEndian.PutUint32(entry, cpu)
		binary.BigEndian.PutUint32(entry[8:], offset)
		binary.BigEndian.PutUint32(entry[12:], uint32(len(thin)))
	}
	universal = append(universal, thin...)
	got, err := fileCodeDirectoryHashes(universal, runtime.GOARCH)
	if err != nil || !(nativeCode{cdhashes: want}).matches(got) {
		t.Fatal("universal slice not selected by architecture", err)
	}
	if _, err := fileCodeDirectoryHashes(thin[:len(thin)/2], runtime.GOARCH); err == nil {
		t.Fatal("truncated signature accepted")
	}
	if _, err := fileCodeDirectoryHashes([]byte(strings.Repeat("not a Mach-O ", 8)), runtime.GOARCH); err == nil {
		t.Fatal("non-Mach-O accepted")
	}
}

func TestHelperProcessIsBoundToTheAcceptedSignature(t *testing.T) {
	accepted := selfCodeDirectoryHashes(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(), helperProcessEnv+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Wait() }()
	if err := checkProcess(cmd.Process.Pid, cdhashRequirement(accepted)); err != nil {
		t.Fatal("helper started from the accepted file rejected", err)
	}
	if err := checkProcess(cmd.Process.Pid, cdhashRequirement([][]byte{bytes.Repeat([]byte{0xab}, 20)})); err == nil {
		t.Fatal("helper accepted for another signature")
	}
	if err := checkProcess(cmd.Process.Pid, teamRequirement("ABCDE12345", helperIdentifier)); err == nil {
		t.Fatal("ad-hoc helper accepted as a team-signed component")
	}
}

func TestTeamRequirementOnlyAcceptsCodeOfThatTeam(t *testing.T) {
	if hostTeam() != "" {
		t.Skip("test binary is team signed")
	}
	if _, err := checkStaticCode("/bin/ls", "anchor apple"); err != nil {
		t.Fatal("system binary rejected by its own anchor", err)
	}
	if _, err := checkStaticCode("/bin/ls", teamRequirement("ABCDE12345", "com.apple.ls")); err == nil {
		t.Fatal("Apple platform binary accepted as another team's component")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := checkStaticCode(exe, teamRequirement("ABCDE12345", embeddedIdentifier)); err == nil {
		t.Fatal("ad-hoc code accepted as a team-signed component")
	}
	if got := teamRequirement("ABCDE12345", helperIdentifier); got != `anchor apple generic and identifier "dev.quincy.sshworkbench.biometric-helper" and certificate leaf[subject.OU] = "ABCDE12345"` {
		t.Fatal("unexpected designated requirement", got)
	}
	for team, valid := range map[string]bool{"ABCDE12345": true, "abcde12345": false, "ABCDE1234": false, `ABCD" or 1`: false, "": false} {
		if validTeam(team) != valid {
			t.Fatal("team identifier misclassified", team)
		}
	}
}

func TestHelperReplyIsBoundedInOneWipedAllocation(t *testing.T) {
	output := newBoundedOutput(8)
	backing := output.data[:cap(output.data)]
	if n, err := output.Write([]byte("secret")); n != 6 || err != nil || output.overflow {
		t.Fatal("reply under the limit not kept", n, err)
	}
	if n, err := output.Write([]byte("-overflow")); n != 9 || err != nil || !output.overflow {
		t.Fatal("excess reply not drained and flagged", n, err)
	}
	if string(output.data) != "secret-o" || &output.data[:cap(output.data)][0] != &backing[0] {
		t.Fatal("reply grew beyond its single allocation", string(output.data))
	}
	output.wipe()
	if !bytes.Equal(backing, make([]byte, 8)) {
		t.Fatal("reply bytes survived wipe", backing)
	}
}
