package tasks

import (
	"encoding/json"
	"flag"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestExplicitPathFlagsResolveAgainstCallerDirectoryBeforeChdir(t *testing.T) {
	caller := t.TempDir()
	t.Chdir(caller)
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	source := fs.String("source", filepath.Join("build", "default.app"), "")
	binary := fs.String("binary", "", "")
	unlisted := fs.String("pkg", "./cmd/x", "")
	empty := fs.String("data-dir", "", "")
	if err := fs.Parse([]string{"-source", "candidate/SmallSSH.app", "-pkg", "./cmd/y", "-data-dir", ""}); err != nil {
		t.Fatal(err)
	}
	if err := absoluteFlagPaths(fs, "source", "binary", "data-dir"); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(wd, "candidate", "SmallSSH.app"); *source != want {
		t.Fatal("explicit path not resolved against the caller", *source, want)
	}
	if *binary != "" || *unlisted != "./cmd/y" || *empty != "" {
		t.Fatal("unset, empty or non-path flags rewritten", *binary, *unlisted, *empty)
	}
	fs = flag.NewFlagSet("y", flag.ContinueOnError)
	source = fs.String("source", filepath.Join("build", "default.app"), "")
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if err := absoluteFlagPaths(fs, "source"); err != nil || *source != filepath.Join("build", "default.app") {
		t.Fatal("module-relative default rewritten", *source, err)
	}
}

func TestInstallReusesNativeHelpersAndIdentityAgent(t *testing.T) {
	for _, want := range []string{
		filepath.Join("Contents", "Resources", "biometric-helper"),
		filepath.Join("Contents", "Resources", "libsmallssh-auth.dylib"),
		filepath.Join("Contents", "Resources", "SmallSSHIdentityAgent.app", "Contents", "MacOS", "SmallSSHIdentityAgent"),
		filepath.Join("Contents", "Resources", "smallsshd"),
	} {
		if !slices.Contains(installedExecutables, want) {
			t.Errorf("install replaces %s with a fresh inode", want)
		}
	}
	root := t.TempDir()
	old, stage := filepath.Join(root, "old.app"), filepath.Join(root, "stage.app")
	for _, rel := range installedExecutables {
		for _, bundle := range []string{old, stage} {
			path := filepath.Join(bundle, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(rel), 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := reuseInstalledExecutables(stage, old); err != nil {
		t.Fatal(err)
	}
	for _, rel := range installedExecutables {
		before, err := os.Stat(filepath.Join(old, rel))
		if err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(filepath.Join(stage, rel))
		if err != nil || !os.SameFile(before, after) {
			t.Fatal("identical component not reused", rel, err)
		}
	}
}

func TestSecurityPlansOneScanPerPlatformWithHostScanner(t *testing.T) {
	logPath := filepath.Join("build", "logs", "security-1.log")
	targets := []target{{"darwin", "arm64"}, {"linux", "amd64"}, {"windows", "amd64"}}
	scans := securityScans(logPath, targets, "", "./cmd/a ./cmd/b", "/db")
	if len(scans) != 3 {
		t.Fatal(scans)
	}
	seen := map[string]bool{}
	for i, scan := range scans {
		if scan.env["GOOS"] != targets[i].goos || scan.env["GOARCH"] != targets[i].goarch || scan.env["GOFLAGS"] != "-mod=vendor" {
			t.Fatal("scan does not select its platform", scan.env)
		}
		if seen[scan.jsonPath] || !strings.HasSuffix(scan.jsonPath, "-"+targets[i].goos+"-"+targets[i].goarch+".json") {
			t.Fatal("platform results share or lose a path", scan.jsonPath)
		}
		seen[scan.jsonPath] = true
		joined := strings.Join(scan.args, " ")
		if !strings.Contains(joined, "-db=file:///db") || !strings.Contains(joined, "-tags=") || !strings.HasSuffix(joined, "./cmd/a ./cmd/b") {
			t.Fatal("source scan arguments", joined)
		}
	}
	scans[0].args[0] = "mutated"
	if scans[1].args[0] == "mutated" {
		t.Fatal("platform scans share an argument slice")
	}
	host := securityScans(logPath, nil, "", "./cmd/a", "")
	if len(host) != 1 || host[0].jsonPath != filepath.Join("build", "logs", "security-1.json") || host[0].env["GOOS"] != "" {
		t.Fatal("default host scan changed", host)
	}
	binary := securityScans(logPath, nil, "/abs/smallsshd", "./cmd/a", "")
	if len(binary) != 1 || !slices.Equal(binary[0].args, []string{"-json", "-mode=binary", "/abs/smallsshd"}) {
		t.Fatal("binary scan", binary)
	}
	if err := runSecurity([]string{"-binary", "x", "-platform", "linux/amd64"}); err == nil {
		t.Fatal("binary scan accepted a foreign platform")
	}
	if err := runSecurity([]string{"-platform", "plan9/amd64"}); err == nil {
		t.Fatal("unknown platform accepted")
	}
}

func TestUIReviewRejectsViewOutputOutsideBuild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink fixtures need Windows developer mode")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module uireviewfixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	views := filepath.Join("build", "views")
	if err := os.MkdirAll(views, 0700); err != nil {
		t.Fatal(err)
	}
	writePNG := func(path string) {
		t.Helper()
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(root, "outside.png")
	writePNG(outside)
	inside := filepath.Join(views, "page.png")
	writePNG(inside)
	if err := os.Symlink(outside, filepath.Join(views, "link.png")); err != nil {
		t.Fatal(err)
	}
	writeView := func(output string) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"Output": output, "Target": map[string]string{"Page": "page"}})
		if err := os.WriteFile(filepath.Join(views, "view.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, escaped := range []string{outside, filepath.Join("build", "..", "outside.png"), filepath.Join(views, "link.png")} {
		writeView(escaped)
		if err := runUIReview([]string{"-input", filepath.Join(views, "*.json"), "-output", filepath.Join("build", "sheet")}); err == nil || !strings.Contains(err.Error(), "build/") {
			t.Fatal("view output outside build/ was read", escaped, err)
		}
	}
	if err := runUIReview([]string{"-input", filepath.Join(views, "*.png"), "-output", filepath.Join("build", "sheet")}); err == nil {
		t.Fatal("linked PNG outside build/ was read")
	}
	if err := os.Remove(filepath.Join(views, "link.png")); err != nil {
		t.Fatal(err)
	}
	writeView(filepath.Join(root, inside))
	if err := runUIReview([]string{"-input", filepath.Join(views, "*.json"), "-output", filepath.Join("build", "sheet")}); err != nil {
		t.Fatal("absolute view output inside build/ rejected", err)
	}
	if _, err := os.Stat(filepath.Join("build", "sheet", "sheet-01.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join("build", "escape")); err != nil {
		t.Fatal(err)
	}
	if err := runUIReview([]string{"-input", filepath.Join(views, "*.json"), "-output", filepath.Join("build", "escape")}); err == nil {
		t.Fatal("output written through a link outside build/")
	}
}
