package desktop

import (
	"runtime"
	"testing"
)

func TestNewStreams(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"http://127.0.0.1:32180", "http://[::1]:32180"} {
		s, err := NewStreams(nil, raw, "secret")
		if err != nil || s.config == nil || s.config.BaseURL != raw || s.config.Token != "secret" {
			t.Fatalf("invalid config for %s: %v", raw, err)
		}
		if runtime.GOOS == "windows" {
			if s.GetConfig() != s.config {
				t.Fatal("Windows must use direct streaming")
			}
		} else if s.GetConfig() != nil {
			t.Fatal("other platforms must retain native streaming")
		}
	}
	s, err := NewStreams(nil, "https://external.example", "")
	if err != nil || s.GetConfig() != nil {
		t.Fatal("external backend must retain proxy")
	}
	for _, raw := range []string{"http://external.example", "http://localhost:32180", "https://127.0.0.1", "http://user@127.0.0.1", "http://127.0.0.1/path", "http://127.0.0.1?query", "://"} {
		if _, err := NewStreams(nil, raw, "secret"); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
