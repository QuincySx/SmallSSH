// build stages the native components and the per-platform CLI, then packages the
// desktop app.
//
// mygo copies resources/<goos> and resources/<goos>-<goarch> into the app's
// resource directory, so those directories are where the generated binaries have
// to be. They hold nothing but build output, git ignores them, and every run
// removes the target's directory first: no file from an earlier build can ship.
// The packaged apps, the disk images and the logs stay in build/, which is also
// ignored, so a build leaves the working tree as it found it.
//
// Two generated files are committed on purpose and rewritten here only when their
// content changes: internal/platform/systemauth/native-hashes.json pins the native
// components the app rejects if they do not match, and
// resources/THIRD_PARTY_NOTICES.txt must ship with the app. -check verifies both
// without writing, for review and CI.
//
// The pinned hashes are always those of the ad-hoc signed components, so they
// stay reproducible. With a Developer ID in mygo.json (macos.signingIdentity)
// the staged components, the CLI, the daemon and the bundle are re-signed with
// it; the app then accepts its components by Team ID and signing identifier
// instead of by hash, and loads them with library validation enabled.
package tasks

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"sshclient/internal/platform/localipc"
	"sshclient/tools/internal/project"
)

const (
	resourcesDir = "resources"
	hashesPath   = "internal/platform/systemauth/native-hashes.json"
	noticesPath  = "resources/THIRD_PARTY_NOTICES.txt"
	entitlements = "native/macos/Desktop.entitlements"
)

// nativeComponents are the macOS components in the app's resources, with the
// signing identifiers internal/platform/systemauth requires of release-signed copies.
// codesign derives a new identifier on every re-sign unless told otherwise.
var nativeComponents = []struct{ name, identifier string }{
	{"biometric-helper", "dev.quincy.sshworkbench.biometric-helper"},
	{"libsmallssh-auth.dylib", "dev.quincy.sshworkbench.auth"},
	{"SmallSSHIdentityAgent.app", "dev.quincy.sshworkbench.identity-agent"},
}

// target is one platform the app is packaged for.
// runBuild stages and packages the app.
func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	platforms := fs.String("platform", "darwin/arm64,linux/amd64,windows/amd64", `comma-separated desktop targets, or "all"`)
	check := fs.Bool("check", false, "只校验已提交的生成文件是否为最新，不写入任何内容")
	generateOnly := fs.Bool("generate-only", false, "只更新许可证与原生指纹，不打包桌面或下载平台运行库")
	if e := parse(fs, args); e != nil {
		return e
	}
	if *check && *generateOnly {
		return errors.New("-check 与 -generate-only 不能同时使用")
	}
	return build(*platforms, *check, *generateOnly)
}

type target struct{ goos, goarch string }

func (t target) String() string { return t.goos + "/" + t.goarch }

// resources is the directory whose contents ship only with this platform's app.
func (t target) resources() string {
	if t.goos == "darwin" {
		return filepath.Join(resourcesDir, "darwin-"+t.goarch)
	}
	return filepath.Join(resourcesDir, t.goos+"-"+t.goarch)
}

func build(platforms string, check, generateOnly bool) error {
	if e := forbidFastTestKDFBuild(); e != nil {
		return e
	}
	if _, e := project.Chdir(); e != nil {
		return e
	}
	if strings.TrimSpace(platforms) == "all" {
		platforms = everyTarget
	}
	targets, e := parseTargets(platforms)
	if e != nil {
		return e
	}
	identity, e := signingIdentity()
	if e != nil {
		return e
	}
	if e = verifyVendorPatch(); e != nil {
		return e
	}
	if !check && !generateOnly {
		release, err := lockBuildResources()
		if err != nil {
			return err
		}
		defer release()
		for _, t := range targets {
			if e = os.RemoveAll(t.resources()); e != nil {
				return e
			}
		}
	}
	if e = stageNotices(check); e != nil {
		return e
	}
	hashes, e := stageNatives(targets, check || generateOnly, identity)
	if e != nil {
		return e
	}
	if e = stageHashes(hashes, check); e != nil {
		return e
	}
	if check {
		fmt.Println("生成文件均为最新：" + noticesPath + "、" + hashesPath)
		return nil
	}
	if generateOnly {
		fmt.Println("生成文件已更新：" + noticesPath + "、" + hashesPath)
		return nil
	}
	for _, t := range targets {
		if e = stageCLI(t, identity); e != nil {
			return e
		}
		if e = stageSignedDaemon(t, identity); e != nil {
			return e
		}
	}
	if e = packageApp(platforms, identity); e != nil {
		return e
	}
	fmt.Printf("已打包 %s，产物在 %s/\n", platforms, project.BundleDir)
	return nil
}

// everyTarget is the release list: every desktop the project ships. `-platform
// all` expands to it, so the workflow and a workstation build the same set.
const everyTarget = "darwin/arm64,darwin/amd64,linux/amd64,linux/arm64,windows/amd64"

func parseTargets(list string) ([]target, error) {
	if strings.TrimSpace(list) == "all" {
		list = everyTarget
	}
	var targets []target
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		goos, goarch, ok := strings.Cut(item, "/")
		if !ok || (goos != "darwin" && goos != "linux" && goos != "windows") || (goarch != "arm64" && goarch != "amd64") {
			return nil, fmt.Errorf("invalid target %q", item)
		}
		targets = append(targets, target{goos, goarch})
	}
	if len(targets) == 0 {
		return nil, errors.New("未指定打包目标")
	}
	return targets, nil
}

// verifyVendorPatch guards the vendored MyGo security fix: a re-vendored tree
// must not silently drop it.
func verifyVendorPatch() error {
	var hashes map[string]string
	b, e := os.ReadFile("patches/vendor-integrity.json")
	if e != nil {
		return e
	}
	if e = json.Unmarshal(b, &hashes); e != nil {
		return e
	}
	for file, expected := range hashes {
		b, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != expected {
			return errors.New("vendored 安全补丁不匹配；请先核对 patches/ 中的补丁")
		}
	}
	return nil
}

// stageNotices collects the license texts of everything vendored, which the app
// has to ship.
func stageNotices(check bool) error {
	var notices strings.Builder
	notices.WriteString("Third-party license texts from vendored dependencies.\n\n")
	e := filepath.WalkDir("vendor", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		n := strings.ToUpper(d.Name())
		if strings.HasPrefix(n, "LICENSE") || strings.HasPrefix(n, "LICENCE") || n == "COPYING" || n == "NOTICE" {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			// Preserve license text while avoiding whitespace-only changes from
			// upstream line endings in the committed generated notice bundle.
			lines := strings.Split(string(b), "\n")
			for i := range lines {
				lines[i] = strings.TrimRight(lines[i], " \t\r")
			}
			fmt.Fprintf(&notices, "\n===== %s =====\n\n%s\n", p, strings.Join(lines, "\n"))
		}
		return nil
	})
	if e != nil {
		return e
	}
	licensePath := "internal/ui/desktop/components/lucide/LICENSE"
	license, err := os.ReadFile(licensePath)
	if err != nil {
		return err
	}
	fmt.Fprintf(&notices, "\n===== Lucide icons (ISC and Feather-derived MIT) =====\n\n%s\n", license)
	const fontRoot = "docs/design/font-notices/"
	for _, p := range []string{
		fontRoot + "NotoSansSC-OFL.txt", fontRoot + "JetBrainsMono-OFL.txt", fontRoot + "Lucide-LICENSE.txt",
	} {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		lines := strings.Split(string(b), "\n")
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " \t\r")
		}
		fmt.Fprintf(&notices, "\n===== %s =====\n\n%s\n", p, strings.Join(lines, "\n"))
	}
	return generate(noticesPath, []byte(notices.String()), check)
}

// signingIdentity is SMALLSSH_SIGNING_IDENTITY if set, else
// macos.signingIdentity from mygo.json, or "-" (ad hoc) when empty.
func signingIdentity() (string, error) {
	if env := strings.TrimSpace(os.Getenv("SMALLSSH_SIGNING_IDENTITY")); env != "" {
		return env, nil
	}
	var configuration struct {
		MacOS struct {
			SigningIdentity string `json:"signingIdentity"`
		} `json:"macos"`
	}
	content, err := os.ReadFile("mygo.json")
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(content, &configuration); err != nil {
		return "", err
	}
	if identity := strings.TrimSpace(configuration.MacOS.SigningIdentity); identity != "" {
		return identity, nil
	}
	return "-", nil
}

func bundleIdentifier() (string, error) {
	var configuration struct {
		Identifier string `json:"identifier"`
	}
	content, err := os.ReadFile("mygo.json")
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(content, &configuration); err != nil {
		return "", err
	}
	id := strings.TrimSpace(configuration.Identifier)
	if id == "" {
		return "", errors.New("mygo.json 缺少 identifier")
	}
	return id, nil
}

func launchAgentPlist(bundleID string) []byte {
	label := bundleID + ".smallsshd"
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>BundleProgram</key>
	<string>Contents/Resources/smallsshd</string>
	<key>AssociatedBundleIdentifiers</key>
	<array>
		<string>%s</string>
	</array>
	<key>ProcessType</key>
	<string>Background</string>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<false/>
</dict>
</plist>
`, label, bundleID))
}

// releaseSigned reports whether identity is a certificate rather than ad hoc.
func releaseSigned(identity string) bool { return identity != "" && identity != "-" }

// signArgs signs with the hardened runtime. A release signature carries the
// secure timestamp notarization requires; ad-hoc output stays reproducible.
func signArgs(identity string) []string {
	args := []string{"--force", "--sign", identity, "--options", "runtime"}
	if releaseSigned(identity) {
		return append(args, "--timestamp")
	}
	return append(args, "--timestamp=none")
}

// signNatives re-signs the components staged in dir with a release identity
// and their fixed identifiers. A bundle is signed after nothing else inside
// it changes, so its seal covers the final executable.
func signNatives(dir, identity string) error {
	for _, component := range nativeComponents {
		path := filepath.Join(dir, component.name)
		if _, err := os.Lstat(path); err != nil {
			return fmt.Errorf("缺少原生组件 %s: %w", component.name, err)
		}
		args := append(signArgs(identity), "--identifier", component.identifier, "--preserve-metadata=entitlements", path)
		if err := run("/usr/bin/codesign", args...); err != nil {
			return err
		}
	}
	return nil
}

// disableLibraryValidation is the entitlement only the ad-hoc build needs.
var disableLibraryValidation = regexp.MustCompile(`\s*<key>com\.apple\.security\.cs\.disable-library-validation</key>\s*<true\s*/>`)

// releaseEntitlements drops library-validation relief from the desktop
// entitlements: every library a release bundle loads carries its Team ID.
func releaseEntitlements(source []byte) []byte {
	return disableLibraryValidation.ReplaceAll(source, nil)
}

// bundleEntitlements returns the entitlements file the outer bundle is sealed
// with and a function that removes it when it was generated.
func bundleEntitlements(identity string) (string, func(), error) {
	if !releaseSigned(identity) {
		return entitlements, func() {}, nil
	}
	source, err := os.ReadFile(entitlements)
	if err != nil {
		return "", nil, err
	}
	file, err := os.CreateTemp("build", "release-entitlements-*.plist")
	if err != nil {
		return "", nil, err
	}
	remove := func() { _ = os.Remove(file.Name()) }
	if _, err = file.Write(releaseEntitlements(source)); err == nil {
		err = file.Close()
	} else {
		_ = file.Close()
	}
	if err != nil {
		remove()
		return "", nil, err
	}
	return file.Name(), remove, nil
}

// stageNatives compiles and signs the macOS components for every darwin target
// and returns the checksums the app verifies them against. Check mode compiles
// into a temporary directory, which is discarded. The checksums always cover
// the ad-hoc signatures; a release identity re-signs the staged copies after.
func stageNatives(targets []target, check bool, identity string) (map[string]string, error) {
	previous, e := os.ReadFile(hashesPath)
	if e != nil {
		return nil, e
	}
	var hashes map[string]string
	if e = json.Unmarshal(previous, &hashes); e != nil {
		return nil, e
	}
	if hashes == nil {
		hashes = map[string]string{}
	}
	if e := os.MkdirAll("build", 0755); e != nil {
		return nil, e
	}
	staging, e := os.MkdirTemp("build", "smallssh-natives-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(staging)
	for _, t := range targets {
		if t.goos != "darwin" {
			continue
		}
		swiftArch := t.goarch
		if t.goarch == "amd64" {
			swiftArch = "x86_64"
		}
		dir := t.resources()
		if check {
			dir = filepath.Join(staging, "darwin-"+t.goarch)
		}
		for _, artifact := range []struct {
			source, name, hashKey string
			library               bool
		}{
			{"Biometric.swift", "biometric-helper", t.String(), false},
			{"EmbeddedBiometric.swift", "libsmallssh-auth.dylib", t.String() + "/embedded", true},
		} {
			out := filepath.Join(dir, artifact.name)
			if e = os.MkdirAll(filepath.Dir(out), 0o755); e != nil {
				return nil, e
			}
			args := []string{"-O", "-target", swiftArch + "-apple-macosx13.0"}
			if artifact.library {
				args = append(args, "-emit-library", "-Xlinker", "-install_name", "-Xlinker", "@rpath/"+artifact.name)
			}
			args = append(args, filepath.Join("native", "macos", artifact.source), "-o", out)
			if e = run("/usr/bin/swiftc", args...); e != nil {
				return nil, e
			}
			// Hardened runtime before hashing: the pinned hash covers this signature.
			if e = run("/usr/bin/codesign", "--force", "--sign", "-", "--options", "runtime", "--timestamp=none", out); e != nil {
				return nil, e
			}
			b, err := os.ReadFile(out)
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(b)
			hashes[artifact.hashKey] = hex.EncodeToString(sum[:])
		}
		agentPath, err := stageIdentityAgent(dir, swiftArch, nil)
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(agentPath)
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(data)
		hashes[t.String()+"/identity"] = hex.EncodeToString(digest[:])
		if !check && releaseSigned(identity) {
			if err := signNatives(dir, identity); err != nil {
				return nil, err
			}
		}
	}
	return hashes, nil
}

// stageHashes writes the checksums of the components this build produced. A run
// that packages only one architecture keeps the checksums of the others, which
// its own builds regenerate.
func stageHashes(hashes map[string]string, check bool) error {
	b, e := json.MarshalIndent(hashes, "", "  ")
	if e != nil {
		return e
	}
	return generate(hashesPath, append(b, '\n'), check)
}

// stageCLI builds the CLI for one platform next to the app, and the legacy name
// existing integrations run.
func stageCLI(t target, identity string) error {
	name, legacy := "smallssh", "ssh-client"
	if t.goos == "windows" {
		name, legacy = name+".exe", legacy+".exe"
	}
	out := filepath.Join(t.resources(), "cli", name)
	if e := os.MkdirAll(filepath.Dir(out), 0o755); e != nil {
		return e
	}
	cmd := exec.Command("go", "build", "-mod=vendor", "-trimpath", "-tags", project.RuntimeTags, "-ldflags", project.ReleaseLinkFlags, "-o", out, "./cmd/ssh-client")
	cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if e := cmd.Run(); e != nil {
		return e
	}
	bundleID, e := bundleIdentifier()
	if e != nil {
		return e
	}
	if e := hardenDarwinExecutable(t, out, identity, bundleID+".smallssh"); e != nil {
		return e
	}
	return stageCLIAlias(t, out, filepath.Join(t.resources(), legacy))
}

func stageCLIAlias(t target, source, alias string) error {
	if t.goos != "darwin" || runtime.GOOS != "darwin" {
		return copyExecutable(source, alias)
	}
	relative, err := filepath.Rel(filepath.Dir(alias), source)
	if err != nil {
		return err
	}
	return os.Symlink(relative, alias)
}

// All builds use MyGo's fixed resources/<platform> staging path. Hold a
// process lock through packaging so one desktop cannot ship the other's daemon.
func lockBuildResources() (func(), error) {
	release, err := localipc.Acquire(filepath.Join("build", "resource-lock"))
	if err != nil {
		return nil, fmt.Errorf("获取打包资源锁失败: %w", err)
	}
	return release, nil
}

// stageDaemon stages the daemon signed ad hoc, as development runs use it.
func stageDaemon(t target) error {
	release, err := lockBuildResources()
	if err != nil {
		return err
	}
	defer release()
	return stageSignedDaemon(t, "-")
}

// stageSignedDaemon builds the fixed helper the app launches beside the
// desktop process. It ships in the resource root, not the CLI subdirectory.
func stageSignedDaemon(t target, identity string) error {
	name := "smallsshd"
	if t.goos == "windows" {
		name += ".exe"
	}
	out := filepath.Join(t.resources(), name)
	if e := os.MkdirAll(filepath.Dir(out), 0o755); e != nil {
		return e
	}
	cmd := exec.Command("go", "build", "-mod=vendor", "-trimpath", "-tags", project.RuntimeTags, "-ldflags", project.ReleaseLinkFlags, "-o", out, "./cmd/smallsshd")
	cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if e := cmd.Run(); e != nil {
		return e
	}
	bundleID, e := bundleIdentifier()
	if e != nil {
		return e
	}
	return hardenDarwinExecutable(t, out, identity, bundleID+".smallsshd")
}

// hardenDarwinExecutable re-signs a pure-Go macOS executable with the
// hardened runtime, so a process of the same user can neither attach a
// debugger to it nor inject libraries through DYLD_* variables. The daemon
// holds the unlocked vault and the quick-unlock envelope; the CLI holds the
// root session while approving. Cross builds from other hosts keep the
// linker signature, as codesign is not available there.
func hardenDarwinExecutable(t target, path, identity, identifier string) error {
	if t.goos != "darwin" || runtime.GOOS != "darwin" {
		return nil
	}
	args := signArgs(identity)
	if identifier != "" {
		args = append(args, "--identifier", identifier)
	}
	args = append(args, path)
	return run("/usr/bin/codesign", args...)
}

// packageApp runs the pinned MyGo CLI, which matches the vendored library read
// from go.mod, so the app is packaged by the same version it links against.
func packageApp(platforms, identity string) error {
	version, e := project.MyGo()
	if e != nil {
		return e
	}
	cmd := exec.Command("go", "run", "github.com/egoist/mygo/cmd/mygo@"+version, "build", "-platform", platforms, "-skip-dmg", "-o", project.BundleDir)
	cmd.Env = project.RuntimeEnv(os.Environ())
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Run(); err != nil {
		return err
	}
	return compactDarwinCLI(platforms, identity)
}

// MyGo follows top-level resource symlinks. Restore the compatibility alias in
// the finished bundle, then reseal it. An ad-hoc bundle reseals only the outer
// signature, so native helper signatures (and their pinned hashes) are not
// changed. MyGo's release signing re-signs the helpers with derived
// identifiers, so a release bundle signs them again with the fixed ones the
// app checks before the outer seal.
func compactDarwinCLI(platforms, identity string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	targets, err := parseTargets(platforms)
	if err != nil {
		return err
	}
	bundleID, err := bundleIdentifier()
	if err != nil {
		return err
	}
	sealEntitlements, removeEntitlements, err := bundleEntitlements(identity)
	if err != nil {
		return err
	}
	defer removeEntitlements()
	for _, target := range targets {
		if target.goos != "darwin" {
			continue
		}
		bundle := filepath.Join(project.BundleDir, "darwin-"+target.goarch, "SmallSSH.app")
		resources := filepath.Join(bundle, "Contents", "Resources")
		source, alias := filepath.Join(resources, "cli", "smallssh"), filepath.Join(resources, "ssh-client")
		a, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(alias)
		if err != nil || !bytes.Equal(a, b) {
			return errors.New("兼容 CLI 与正式 CLI 不一致，不能合并")
		}
		temporary := alias + ".alias"
		if err := os.Symlink(filepath.Join("cli", "smallssh"), temporary); err != nil {
			return err
		}
		if err := os.Rename(temporary, alias); err != nil {
			_ = os.Remove(temporary)
			return err
		}
		// Embed the SMAppService LaunchAgent plist so macOS attributes the
		// independent smallsshd daemon's Local Network access to SmallSSH.app.
		agentDir := filepath.Join(bundle, "Contents", "Library", "LaunchAgents")
		if err := os.MkdirAll(agentDir, 0o755); err != nil {
			return err
		}
		agentPlistPath := filepath.Join(agentDir, bundleID+".smallsshd.plist")
		if err := os.WriteFile(agentPlistPath, launchAgentPlist(bundleID), 0o644); err != nil {
			return err
		}
		if releaseSigned(identity) {
			if err := signNatives(resources, identity); err != nil {
				return err
			}
			// Re-sign bundled runtime libraries and Go helpers with the same
			// Team ID so hardened library validation accepts them at launch.
			if ghostty := filepath.Join(resources, "libghostty-vt.dylib"); fileExists(ghostty) {
				args := append(signArgs(identity), "--preserve-metadata=identifier", ghostty)
				if err := run("/usr/bin/codesign", args...); err != nil {
					return err
				}
			}
			if err := hardenDarwinExecutable(target, filepath.Join(resources, "smallsshd"), identity, bundleID+".smallsshd"); err != nil {
				return err
			}
			if err := hardenDarwinExecutable(target, source, identity, bundleID+".smallssh"); err != nil {
				return err
			}
		}
		// Reseal with the hardened runtime. An ad-hoc desktop loads the bundled
		// ad-hoc terminal and authentication libraries, so only library
		// validation is relaxed there; a release bundle keeps it. Debugger
		// attach and DYLD_* injection stay refused in both.
		args := append(signArgs(identity), "--entitlements", sealEntitlements, "--preserve-metadata=identifier", bundle)
		if err := run("/usr/bin/codesign", args...); err != nil {
			return err
		}
		if err := run("/usr/bin/codesign", "--verify", "--deep", "--strict", bundle); err != nil {
			return err
		}
	}
	return nil
}

// generate writes b to path unless it is already there, and in check mode
// reports a committed file that a build would change.
func generate(path string, b []byte, check bool) error {
	old, e := os.ReadFile(path)
	switch {
	case e == nil && bytes.Equal(old, b):
		return nil
	case e != nil && !os.IsNotExist(e):
		return e
	}
	if check {
		return fmt.Errorf("%s 不是最新；运行 go run ./tools/build 更新并提交", path)
	}
	if e = os.MkdirAll(filepath.Dir(path), 0o755); e != nil {
		return e
	}
	if e = os.WriteFile(path, b, 0o644); e != nil {
		return e
	}
	fmt.Println("已更新 " + path)
	return nil
}

func run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	return cmd.Run()
}

func fileExists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// Replace the alias through a temporary file instead of truncating the old executable.
func copyExecutable(src, dst string) error {
	b, e := os.ReadFile(src)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+"-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = f.Chmod(0o755); e != nil {
		return e
	}
	if _, e = f.Write(b); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), dst)
}
