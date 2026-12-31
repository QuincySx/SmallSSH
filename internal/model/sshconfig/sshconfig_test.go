package sshconfig

import (
	"strings"
	"testing"
)

func TestParseInheritsStarDefaultsAndSkipsWildcards(t *testing.T) {
	raw := `
Include ~/.ssh/config.d/*

Host *
    User ops
    Port 2222
    IdentityFile ~/.ssh/id_ed25519

Host prod-web prod-api
    HostName 10.0.1.10
    User deploy

Host *.internal !bastion.internal
    User ignored

Host bastion
    HostName 203.0.113.5
    Port 22

Host app-behind-bastion
    HostName=10.0.2.20
    ProxyJump bastion

Match host foo
    User bar
`
	res, err := Parse(strings.NewReader(raw), "fallback", "/Users/tester")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 4 {
		t.Fatalf("got %d entries, want 4: %+v", len(res.Entries), res.Entries)
	}
	if res.Entries[0].Alias != "prod-web" || res.Entries[0].HostName != "10.0.1.10" || res.Entries[0].User != "deploy" || res.Entries[0].Port != 2222 || res.Entries[0].IdentityFile != "/Users/tester/.ssh/id_ed25519" {
		t.Fatalf("unexpected prod-web entry: %+v", res.Entries[0])
	}
	if res.Entries[2].Alias != "bastion" || res.Entries[2].Port != 22 || res.Entries[2].User != "ops" {
		t.Fatalf("unexpected bastion entry: %+v", res.Entries[2])
	}
	if res.Entries[3].Alias != "app-behind-bastion" || res.Entries[3].ProxyJump != "bastion" || res.Entries[3].HostName != "10.0.2.20" {
		t.Fatalf("unexpected app-behind-bastion entry: %+v", res.Entries[3])
	}
	if len(res.Diagnostics) < 3 {
		t.Fatalf("expected diagnostics for Include, wildcards, Match; got %v", res.Diagnostics)
	}
}

func TestFormatRoundTripSanitizesInjection(t *testing.T) {
	formatted := Format([]ExportEntry{
		{Alias: "Prod Server\nProxyCommand evil", HostName: "10.0.1.10", Port: 2200, User: "root", ProxyJump: "bastion"},
		{Alias: "plain", HostName: "10.0.1.11", Port: 22, User: "ubuntu"},
	})
	if strings.Contains(formatted, "\nProxyCommand") {
		t.Fatalf("exported config allowed newline directive injection:\n%s", formatted)
	}
	parsed, err := Parse(strings.NewReader(formatted), "fallback", "/Users/tester")
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Entries) != 2 {
		t.Fatalf("round-trip lost entries: %+v", parsed.Entries)
	}
	if parsed.Entries[0].HostName != "10.0.1.10" || parsed.Entries[0].Port != 2200 || parsed.Entries[0].ProxyJump != "bastion" {
		t.Fatalf("unexpected round-trip entry 0: %+v", parsed.Entries[0])
	}
	if parsed.Entries[1].Alias != "plain" || parsed.Entries[1].Port != 22 || parsed.Entries[1].User != "ubuntu" {
		t.Fatalf("unexpected round-trip entry 1: %+v", parsed.Entries[1])
	}
}
