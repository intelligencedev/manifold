package desktop

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBrowserOpenExternalURLRejectsUntrustedURLs(t *testing.T) {
	browser := &Browser{open: func(url string) error {
		t.Errorf("opened %q", url)
		return nil
	}}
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

func TestBrowserOpenExternalURLOpensAllowlistedURL(t *testing.T) {
	var opened string
	browser := &Browser{open: func(url string) error {
		opened = url
		return nil
	}}
	require.NoError(t, browser.OpenExternalURL(" https://auth.openai.com/oauth/authorize?client_id=test "))
	require.Equal(t, "https://auth.openai.com/oauth/authorize?client_id=test", opened)

	browser.open = func(string) error { return errors.New("no browser") }
	require.ErrorContains(t, browser.OpenExternalURL("https://claude.ai/oauth"), "no browser")
}
