package identityagent

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func syntheticPublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// userauthPayload builds the data an OpenSSH client asks the agent to sign.
// A nil host produces plain "publickey"; extra is appended verbatim.
func userauthPayload(session []byte, user string, key, host ssh.PublicKey, extra []byte) []byte {
	method := "publickey"
	if host != nil {
		method = "publickey-hostbound-v00@openssh.com"
	}
	data := ssh.Marshal(struct {
		Session               []byte
		Message               byte
		User, Service, Method string
		Signed                bool
		Algorithm             string
		Key                   []byte
	}{session, 50, user, "ssh-connection", method, true, key.Type(), key.Marshal()})
	if host != nil {
		data = append(data, ssh.Marshal(struct{ Key []byte }{host.Marshal()})...)
	}
	return append(data, extra...)
}

func requireUnknownTarget(t *testing.T, name string, target signTarget) {
	t.Helper()
	if target != unknownTarget {
		t.Fatalf("%s was presented as %#v, want unknown purpose without a batch", name, target)
	}
}

func TestSigningTargetRejectsPayloadForAnotherKey(t *testing.T) {
	requested, other, host := syntheticPublicKey(t), syntheticPublicKey(t), syntheticPublicKey(t)
	session := []byte("synthetic session")
	if bound := signingTarget(userauthPayload(session, "tester", requested, host, nil), requested); bound.Kind != "login" || bound.Batch == "" {
		t.Fatal("matching host-bound login lost its label", bound)
	}
	requireUnknownTarget(t, "host-bound login for another key", signingTarget(userauthPayload(session, "tester", other, host, nil), requested))
	requireUnknownTarget(t, "plain login for another key", signingTarget(userauthPayload(session, "tester", other, nil, nil), requested))
	requireUnknownTarget(t, "login without a requested key", signingTarget(userauthPayload(session, "tester", requested, host, nil), nil))
}

func TestSigningTargetRequiresSessionIdentifier(t *testing.T) {
	key, host := syntheticPublicKey(t), syntheticPublicKey(t)
	requireUnknownTarget(t, "host-bound login without session", signingTarget(userauthPayload(nil, "tester", key, host, nil), key))
	requireUnknownTarget(t, "plain login without session", signingTarget(userauthPayload(nil, "tester", key, nil, nil), key))
}

func TestSigningTargetRejectsTrailingFields(t *testing.T) {
	key, host := syntheticPublicKey(t), syntheticPublicKey(t)
	session := []byte("synthetic session")
	if plain := signingTarget(userauthPayload(session, "tester", key, nil, nil), key); plain.Kind != "login" || plain.Detail != "tester" {
		t.Fatal("standard publickey login was not recognised", plain)
	}
	requireUnknownTarget(t, "plain login with trailing bytes", signingTarget(userauthPayload(session, "tester", key, nil, []byte{0}), key))
	requireUnknownTarget(t, "plain login with a smuggled host key", signingTarget(userauthPayload(session, "tester", key, nil, ssh.Marshal(struct{ Key []byte }{host.Marshal()})), key))
	requireUnknownTarget(t, "host-bound login with trailing bytes", signingTarget(userauthPayload(session, "tester", key, host, []byte("x")), key))
}

func TestBatchKeyFieldsCannotCollide(t *testing.T) {
	for _, pair := range [][2][]string{
		{{"connection", "a:b", "c"}, {"connection", "a", "b:c"}},
		{{"connection", "a:1:b", ""}, {"connection", "a", "b"}},
		{{"signature", "connection:1:x"}, {"connection", "x"}},
		{{"connection", "", "ab"}, {"connection", "a", "b"}},
	} {
		first, second := batchKey(pair[0][0], pair[0][1:]...), batchKey(pair[1][0], pair[1][1:]...)
		if first == second {
			t.Fatalf("batch keys collide: %q", first)
		}
	}
	key, host, other := syntheticPublicKey(t), syntheticPublicKey(t), syntheticPublicKey(t)
	session := []byte("synthetic session")
	fp := ssh.FingerprintSHA256(host)
	forged := signingTarget(userauthPayload(session, "tester:"+fp, key, other, nil), key)
	genuine := signingTarget(userauthPayload(session, "tester", key, host, nil), key)
	if forged.Batch == "" || genuine.Batch == "" || forged.Batch == genuine.Batch {
		t.Fatalf("user text reproduced another connection batch: %q / %q", forged.Batch, genuine.Batch)
	}
	if strings.Count(genuine.Batch, ":") < 4 {
		t.Fatal("batch key is not length-prefixed", genuine.Batch)
	}
}

func TestAgentForwardsVerifiedCallerIdentityAndDegradesForeignLogin(t *testing.T) {
	b := newFakeBackend(t)
	_, path := startFake(t, b)
	client, _ := agentClient(t, path)
	keys, err := client.List()
	if err != nil || len(keys) != 1 {
		t.Fatal(keys, err)
	}
	pub, err := ssh.ParsePublicKey(keys[0].Blob)
	if err != nil {
		t.Fatal(err)
	}
	host := syntheticPublicKey(t)
	session := []byte("synthetic session")
	bound := userauthPayload(session, "tester", pub, host, nil)
	foreign := userauthPayload(session, "tester", syntheticPublicKey(t), host, nil)
	for _, data := range [][]byte{bound, foreign} {
		sig, err := client.Sign(pub, data)
		if err != nil {
			t.Fatal(err)
		}
		if err = pub.Verify(data, sig); err != nil {
			t.Fatal(err)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var signs []command
	for _, c := range b.calls {
		if c.Action == "sign" {
			signs = append(signs, c)
		}
	}
	if len(signs) != 2 {
		t.Fatal("unexpected sign count", len(signs))
	}
	for _, c := range signs {
		if c.ProcessInstance == "" || c.ExecutableID == "" {
			t.Fatal("sign request lost the verified caller identity", c.ProcessInstance, c.ExecutableID)
		}
	}
	if signs[0].Batch != batchKey("connection", "tester", ssh.FingerprintSHA256(host)) || signs[0].TargetKind != "login" {
		t.Fatal("host-bound login lost its batch", signs[0].Batch)
	}
	if signs[1].Batch != "" || signs[1].TargetKind != "" || signs[1].Target != unknownTarget.Label {
		t.Fatal("login payload for another key was labelled or batched", signs[1].Target, signs[1].Batch)
	}
}
