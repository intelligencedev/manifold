package browser

import "testing"

func TestValidChromeOrigin(t *testing.T) {
	for origin, valid := range map[string]bool{"https://docs.example.org": true, "https://example.com": true, "https://*": false, "https://localhost": false, "http://example.org": false, "https://example.org/path": false, "https://192.168.1.20": false, "https://example.internal": false, "https://example.org:443": false, "https://example..org": false} {
		if ValidChromeOrigin(origin) != valid {
			t.Errorf("%q expected %v", origin, valid)
		}
	}
}
