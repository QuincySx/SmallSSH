package tasks

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var repositoryRoot = filepath.Join("..", "..", "..")

func TestSigningIdentityComesFromMyGoConfigurationAndDefaultsToAdHoc(t *testing.T) {
	t.Setenv("SMALLSSH_SIGNING_IDENTITY", "")
	for configuration, want := range map[string]string{
		`{"macos":{}}`:                       "-",
		`{"macos":{"signingIdentity":"  "}}`: "-",
		`{"macos":{"signingIdentity":"-"}}`:  "-",
		`{"macos":{"signingIdentity":"Developer ID Application: Example (ABCDE12345)"}}`: "Developer ID Application: Example (ABCDE12345)",
	} {
		t.Chdir(t.TempDir())
		if err := os.WriteFile("mygo.json", []byte(configuration), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := signingIdentity()
		if err != nil || got != want {
			t.Fatalf("%s: got %q, %v; want %q", configuration, got, err, want)
		}
	}
	t.Chdir(t.TempDir())
	if _, err := signingIdentity(); err == nil {
		t.Fatal("missing mygo.json accepted")
	}
	t.Setenv("SMALLSSH_SIGNING_IDENTITY", "Apple Development: Example (TEAM123456)")
	got, err := signingIdentity()
	if err != nil || got != "Apple Development: Example (TEAM123456)" {
		t.Fatalf("env override: got %q, %v", got, err)
	}
}

func TestLaunchAgentPlistLinksDaemonToAppBundle(t *testing.T) {
	raw := launchAgentPlist("dev.quincy.sshworkbench.preview")
	text := string(raw)
	for _, want := range []string{
		"<string>dev.quincy.sshworkbench.preview.smallsshd</string>",
		"<string>Contents/Resources/smallsshd</string>",
		"<key>AssociatedBundleIdentifiers</key>",
		"<string>dev.quincy.sshworkbench.preview</string>",
		"<key>RunAtLoad</key>",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("LaunchAgent plist missing %s:\n%s", want, text)
		}
	}
	decoder := xml.NewDecoder(strings.NewReader(text))
	decoder.Strict = true
	for {
		if _, err := decoder.Token(); err != nil {
			if err == io.EOF {
				break
			}
			t.Fatalf("LaunchAgent plist invalid XML: %v", err)
		}
	}
}

func TestReleaseSignaturesAreHardenedAndTimestamped(t *testing.T) {
	adHoc := signArgs("-")
	release := signArgs("Developer ID Application: Example (ABCDE12345)")
	for _, args := range [][]string{adHoc, release} {
		if !slices.Contains(args, "runtime") || !slices.Contains(args, "--force") {
			t.Fatal("signature without hardened runtime", args)
		}
	}
	if !slices.Contains(adHoc, "--timestamp=none") || slices.Contains(adHoc, "--timestamp") {
		t.Fatal("ad-hoc signature is not reproducible", adHoc)
	}
	if !slices.Contains(release, "--timestamp") || slices.Contains(release, "--timestamp=none") {
		t.Fatal("release signature lacks the secure timestamp notarization needs", release)
	}
	if releaseSigned("") || releaseSigned("-") || !releaseSigned("ABCDEF0123456789ABCDEF0123456789ABCDEF01") {
		t.Fatal("release identity misclassified")
	}
}

func TestReleaseEntitlementsKeepLibraryValidation(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(repositoryRoot, entitlements))
	if err != nil {
		t.Fatal(err)
	}
	const key = "com.apple.security.cs.disable-library-validation"
	if !strings.Contains(string(source), "<key>"+key+"</key>") {
		t.Fatal("ad-hoc desktop entitlements no longer relax library validation; revisit releaseEntitlements")
	}
	release := releaseEntitlements(source)
	if strings.Contains(string(release), "<key>"+key+"</key>") || strings.Contains(string(release), "<true/>") {
		t.Fatal("release entitlements still disable library validation", string(release))
	}
	decoder := xml.NewDecoder(strings.NewReader(string(release)))
	decoder.Strict = true
	var dict bool
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal("release entitlements are not well-formed", err)
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "dict" {
			dict = true
		}
	}
	if !dict {
		t.Fatal("release entitlements lost their dictionary")
	}
	other := []byte("<dict><key>com.apple.security.cs.allow-jit</key><true/>\n\t<key>" + key + "</key>\n\t<true/></dict>")
	if got := string(releaseEntitlements(other)); got != "<dict><key>com.apple.security.cs.allow-jit</key><true/></dict>" {
		t.Fatal("unrelated entitlements changed", got)
	}
}

// internal/platform/systemauth requires these identifiers of release-signed components.
func TestNativeIdentifiersMatchTheAppsRequirements(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(repositoryRoot, "internal", "platform", "systemauth", "darwin.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, component := range nativeComponents {
		if !strings.Contains(string(source), `"`+component.identifier+`"`) {
			t.Fatalf("%s is signed as %s, which internal/platform/systemauth does not require", component.name, component.identifier)
		}
	}
}
