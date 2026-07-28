package desktop

import "testing"

func TestBrowserOpenExternalURLRejectsUntrustedURLs(t *testing.T) {
	browser := NewBrowser()
	for _, rawURL := range []string{
		"http://auth.openai.com/oauth/authorize",
		"file:///tmp/credentials",
		"manifold://chat",
		"https://evil.example/oauth",
	} {
		if err := browser.OpenExternalURL(rawURL); err == nil {
			t.Fatalf("OpenExternalURL(%q) unexpectedly succeeded", rawURL)
		}
	}
}

func TestBrowserOpenExternalURLRequiresStartup(t *testing.T) {
	browser := NewBrowser()
	if err := browser.OpenExternalURL("https://auth.openai.com/oauth/authorize?client_id=test"); err == nil {
		t.Fatal("expected browser without Wails startup context to fail")
	}
}
