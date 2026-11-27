package monitor

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

// loginShells are the local stand-ins for a server account's login shell. zsh
// runs without user rc files, with its default NOMATCH and with RC_QUOTES.
func loginShells(t *testing.T) map[string][]string {
	t.Helper()
	shells := map[string][]string{"sh": {"/bin/sh", "-c"}}
	if path, err := exec.LookPath("zsh"); err == nil {
		shells["zsh"] = []string{path, "-f", "-c"}
		shells["zsh-rcquotes"] = []string{path, "-f", "-o", "rcquotes", "-c"}
	}
	for _, name := range []string{"bash", "dash", "fish"} {
		if path, err := exec.LookPath(name); err == nil {
			shells[name] = []string{path, "-c"}
		}
	}
	if _, ok := shells["zsh"]; !ok && runtime.GOOS == "darwin" {
		t.Fatal("macOS fixture requires /bin/zsh")
	}
	return shells
}

func runShell(shell []string, command string, env ...string) ([]byte, error) {
	cmd := exec.Command(shell[0], append(shell[1:], command)...)
	cmd.Env = append(os.Environ(), env...)
	return cmd.Output()
}

// fishWord decodes a word the way fish does. In single quotes fish still
// unescapes \\ and \', unlike POSIX shells; the wrapper must not depend on it.
func fishWord(word string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(word); {
		quote := word[i]
		if quote != '\'' && quote != '"' {
			return "", errors.New("unquoted character in remote command")
		}
		i++
		for ; i < len(word) && word[i] != quote; i++ {
			if word[i] == '\\' && i+1 < len(word) && (word[i+1] == '\\' || word[i+1] == quote || quote == '"' && word[i+1] == '$') {
				i++
			} else if quote == '"' && word[i] == '$' {
				return "", errors.New("fish would expand a variable")
			}
			out.WriteByte(word[i])
		}
		if i == len(word) {
			return "", errors.New("unterminated quote")
		}
		i++
	}
	return out.String(), nil
}

func TestRemoteScriptsReachShUnchangedFromEveryLoginShell(t *testing.T) {
	for name, test := range map[string]struct {
		command, script string
		program         bool
	}{
		"stats":        {Command, linuxSampler + portCommand + "true\n", true},
		"docker":       {DockerCommand, dockerInventory, true},
		"docker-stats": {DockerStatsCommand, dockerStats, true},
		"quotes":       {posixShell(`a'b\c\\d\'e''f"$HOME"` + "\n"), `a'b\c\\d\'e''f"$HOME"` + "\n", false},
	} {
		word, ok := strings.CutPrefix(test.command, "/bin/sh -c ")
		word, trailing := strings.CutSuffix(word, "\n")
		if !ok || !trailing {
			t.Fatalf("%s is not a single /bin/sh invocation", name)
		}
		if decoded, err := fishWord(word); err != nil || decoded != test.script {
			t.Errorf("%s: fish would pass a different script: %v", name, err)
		}
		for shellName, shell := range loginShells(t) {
			out, err := runShell(shell, "printf %s "+word)
			if err != nil || string(out) != test.script {
				t.Errorf("%s via %s: sh would receive a different script: %v", name, shellName, err)
			}
		}
		if !test.program {
			continue
		}
		if out, err := exec.Command("/bin/sh", "-n", "-c", test.script).CombinedOutput(); err != nil {
			t.Errorf("%s: invalid POSIX syntax: %v %s", name, err, out)
		}
	}
	for name, script := range map[string]string{"docker": dockerInventory, "docker-stats": dockerStats} {
		if strings.Contains(script, "'") || strings.Contains(script, `\\`) {
			t.Errorf("%s breaks its literal single-quoted wrapper", name)
		}
	}
}

func TestLinuxSamplerRunsUnderEveryLoginShell(t *testing.T) {
	for name, shell := range loginShells(t) {
		cmd := exec.Command(shell[0], append(shell[1:], Command)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if runtime.GOOS == "linux" {
			if err != nil {
				t.Fatalf("%s: %v %s", name, err, stderr.String())
			}
			if _, err := Parse(stdout.String(), nil); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			continue
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 69 || stderr.String() != "Linux /proc is required\n" {
			t.Fatalf("%s: sampler did not reach its own /proc guard: %v %q", name, err, stderr.String())
		}
	}
}

func TestDockerErrorNoteKeepsUTF8WhenTruncated(t *testing.T) {
	var text strings.Builder
	text.WriteString("@@DOCKER_STATUS\nunavailable\n@@DOCKER_ERROR\n")
	for range 100 {
		text.WriteString("权限不足：无法连接 Docker 守护进程\n")
	}
	d := ParseInventory(text.String()).Docker
	if d == nil || len(d.Note) > 1024 || len(d.Note) < 1020 || !utf8.ValidString(d.Note) {
		t.Fatal("docker note split a multi-byte character", len(d.Note))
	}
	for limit := range 8 {
		if got := truncateUTF8("a中文😊", limit); !utf8.ValidString(got) || len(got) > limit || !strings.HasPrefix("a中文😊", got) {
			t.Fatalf("limit %d: %q", limit, got)
		}
	}
}
