package webui

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegisterFrontend(t *testing.T) {
	mux := http.NewServeMux()
	err := RegisterFrontend(mux, Options{})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.Skip("frontend dist is not built; run make frontend")
		}
		t.Fatalf("RegisterFrontend() error = %v", err)
	}

	resp := httptest.NewRecorder()
	mux.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/", nil))

	if resp.Code != http.StatusOK && resp.Code != http.StatusNotModified {
		t.Fatalf("unexpected status: %d", resp.Code)
	}
}

func TestRegisterFrontendInvalidProxy(t *testing.T) {
	mux := http.NewServeMux()
	if err := RegisterFrontend(mux, Options{DevProxy: "://invalid::"}); err == nil {
		t.Fatal("expected error for invalid proxy url")
	}
}

func TestRegisterFrontendSetsDocumentHost(t *testing.T) {
	mux := http.NewServeMux()
	err := RegisterFrontend(mux, Options{DocumentHost: "desktop"})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.Skip("frontend dist is not built; run make frontend")
		}
		t.Fatalf("RegisterFrontend() error = %v", err)
	}

	resp := httptest.NewRecorder()
	mux.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/chat", nil))

	if resp.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", resp.Code)
	}
	if !strings.Contains(resp.Body.String(), `data-host="desktop"`) {
		t.Fatal("expected desktop host attribute in index document")
	}
}

func TestSetDocumentHostEscapesAttribute(t *testing.T) {
	got := string(setDocumentHost([]byte(`<html lang="en">`), `desktop" test`))
	want := `<html data-host="desktop&#34; test" lang="en">`
	if got != want {
		t.Fatalf("setDocumentHost() = %q, want %q", got, want)
	}
}
