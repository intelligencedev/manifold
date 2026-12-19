package browser

import "testing"

func TestValidChromeOrigin(t *testing.T) {
	for origin, valid := range map[string]bool{"https://docs.example.org": true, "https://example.com": true, "https://*": false, "https://localhost": false, "http://example.org": false, "https://example.org/path": false, "https://192.168.1.20": false, "https://example.internal": false, "https://example.org:443": false, "https://example..org": false,
		"http://127.0.0.1:3000": true, "http://localhost:8080": true, "http://127.0.0.1": true, "http://127.0.0.1:0": false, "http://127.0.0.1:70000": false,
		"http://127.0.0.1:3000/": false, "https://127.0.0.1:3000": false, "http://127.0.0.2:3000": false, "http://192.168.1.20:3000": false,
		"http://localhost.example.org": false, "http://user@127.0.0.1:3000": false, "http://[::1]:3000": false} {
		if ValidChromeOrigin(origin) != valid {
			t.Errorf("%q expected %v", origin, valid)
		}
	}
}
