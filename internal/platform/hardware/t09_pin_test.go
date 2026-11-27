package hardware

import (
	"crypto"
	"crypto/sha256"
	"testing"
)

// The fixture key does not set CKA_ALWAYS_AUTHENTICATE, so the session login
// is the PIN's only use and no copy may stay in the session afterwards.
func TestPKCS11SessionDropsPINWithoutAlwaysAuthenticate(t *testing.T) {
	config := moduleFixture(t)
	module, err := openNative(config)
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	if _, err = module.keys(config, true); err != nil {
		t.Fatal(err)
	}
	if module.alwaysAuthenticate {
		t.Fatal("fixture unexpectedly requires a login per signature")
	}
	if module.pin != nil {
		t.Fatalf("session kept a %d-byte PIN copy", len(module.pin))
	}
	digest := sha256.Sum256([]byte("synthetic signing input"))
	if _, err = module.sign(digest[:], crypto.SHA256); err != nil {
		t.Fatalf("sign without a retained PIN: %v", err)
	}
}
