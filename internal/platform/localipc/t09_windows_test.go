package localipc

import (
	"context"
	"errors"
	"testing"
)

func TestPipeNameRefusesAnUnknownUser(t *testing.T) {
	original := identity
	identity = func() (string, error) { return "", errors.New("synthetic token failure") }
	defer func() { identity = original }()
	dir := t.TempDir()
	if name, err := pipeName(dir); err == nil {
		t.Fatalf("pipeName = %q without a user identity", name)
	}
	if c, err := Dial(context.Background(), dir); err == nil {
		c.Close()
		t.Fatal("Dial succeeded without a user identity")
	}
	identity = func() (string, error) { return "", nil }
	if name, err := pipeName(dir); err == nil {
		t.Fatalf("pipeName = %q for an empty user identity", name)
	}
}
