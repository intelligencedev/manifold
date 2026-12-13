package desktopdiscovery

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestResolver_ExplicitBaseURLAndToken(t *testing.T) {
	resolver := NewResolver(nil).WithBaseURL("http://127.0.0.1:1").WithToken("secret")
	if got := resolver.BaseURL(); got != "http://127.0.0.1:1" {
		t.Fatalf("unexpected base url: %q", got)
	}
	if got := resolver.Token(); got != "secret" {
		t.Fatalf("unexpected token: %q", got)
	}
}

func TestResolver_InjectsTokenHeader(t *testing.T) {
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Manifold-Desktop-Token")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	resolver := NewResolver(nil).WithBaseURL(srv.URL).WithToken("desktop-token-123")
	resp, err := resolver.Client().Get(srv.URL)
	if err != nil {
		t.Fatalf("request error: %v", err)
	}
	resp.Body.Close()
	if gotToken != "desktop-token-123" {
		t.Fatalf("expected token header, got %q", gotToken)
	}
}

// isolateHome keeps the tests away from a running app's discovery record.
func isolateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func TestRemoveKeepsAnotherProcessRecord(t *testing.T) {
	isolateHome(t)
	path := DiscoveryFilePath()
	record, err := json.Marshal(Discovery{PID: os.Getppid(), BaseURL: "http://127.0.0.1:9999", Token: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, record, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Remove(); err != nil {
		t.Fatalf("remove: %v", err)
	}
	kept, err := os.ReadFile(path)
	if err != nil || string(kept) != string(record) {
		t.Fatalf("record = %q, err = %v, want it unchanged", kept, err)
	}
}

func TestWriteRemoveRoundTrip(t *testing.T) {
	isolateHome(t)
	path := DiscoveryFilePath()

	if err := Write("http://127.0.0.1:9999", "tok"); err != nil {
		t.Fatalf("write: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600, got %o", perm)
	}
	if err := Remove(); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected file removed, got %v", err)
	}
}
