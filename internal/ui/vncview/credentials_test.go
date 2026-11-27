package vncview

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestVNCCredentialsPrivateOriginAndBoundSave(t *testing.T) {
	s, err := StartDirect(context.Background(), "192.0.2.10:5900", "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	value := Credentials{Username: "fixture", Password: "synthetic-secret", Remember: true}
	var saves int
	s.ConfigureCredentials(value, func(_ context.Context, got Credentials) error {
		if got != value {
			t.Error("wrong credentials")
		}
		saves++
		return nil
	})
	client := viewerClient(t, s)
	for _, origin := range []string{"", "https://untrusted.invalid", s.origin} {
		body, _ := json.Marshal(value)
		r, _ := http.NewRequest(http.MethodPost, s.URL()+"credentials", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if origin == s.origin && response.StatusCode != http.StatusNoContent || origin != s.origin && response.StatusCode < 400 {
			t.Fatal("origin isolation failed", response.StatusCode)
		}
	}
	if saves != 1 {
		t.Fatal("save callback escaped fixed origin")
	}
	readConfig := func() Credentials {
		t.Helper()
		response, err := client.Get(s.URL() + "config.json")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var config struct{ Credentials Credentials }
		if err := json.NewDecoder(response.Body).Decode(&config); err != nil {
			t.Fatal(err)
		}
		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("configuration is cacheable")
		}
		return config.Credentials
	}
	if readConfig() != value {
		t.Fatal("saved credentials unavailable")
	}
	// The page keeps the login for reconnects; the server serves it once.
	if again := readConfig(); again != (Credentials{Remember: true}) {
		t.Fatal("configuration served the saved password twice", again)
	}
	body, _ := json.Marshal(value)
	r, _ := http.NewRequest(http.MethodPost, s.URL()+"credentials", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", s.origin)
	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent || s.currentCredentials() != (Credentials{Remember: true}) {
		t.Fatal("saved login was retained after the page consumed it", response.StatusCode)
	}
	s.Close()
	if s.currentCredentials() != (Credentials{}) {
		t.Fatal("closed viewer retained credentials")
	}
}

func TestVNCCredentialSaveIsCancelledWithViewer(t *testing.T) {
	s, err := StartDirect(context.Background(), "192.0.2.10:5900", "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	started, cancelled := make(chan struct{}), make(chan struct{})
	s.ConfigureCredentials(Credentials{Remember: true}, func(ctx context.Context, _ Credentials) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	})
	client := viewerClient(t, s)
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		r, _ := http.NewRequest(http.MethodPost, s.URL()+"credentials", bytes.NewReader([]byte(`{"password":"synthetic","remember":true}`)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", s.origin)
		if response, err := client.Do(r); err == nil {
			response.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("save did not start")
	}
	s.Close()
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("closing viewer left the vault save blocked")
	}
	<-requestDone
}
