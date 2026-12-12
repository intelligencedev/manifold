package cli

import "testing"

func TestOsaScriptRequiresInput(t *testing.T) {
	for _, raw := range []string{`{"command":"osascript","timeout_seconds":10}`, `{"command":"/usr/bin/osascript","args":[]}`} {
		if _, err := decodeRunArgs([]byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`{"command":"osascript","args":["-e","return 1"]}`, `{"command":"osascript","stdin":"return 1"}`, `{"command":"pwd"}`} {
		if _, err := decodeRunArgs([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
}
