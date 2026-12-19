package browser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A loopback address is a single site the user picks in connected Chrome.
// It is never part of the wide scope or of the isolated browser.
func TestLocalSiteIsConnectedChromeOnly(t *testing.T) {
	t.Parallel()
	const local = "http://127.0.0.1:3000"

	link := &chromeLink{site: local, done: make(chan struct{})}
	chat, err := NewManagedChat(&Service{driver: link}, []string{local}, false)
	require.NoError(t, err)
	require.Equal(t, []string{local}, chat.origins)

	for _, site := range []string{"http://127.0.0.1:3000/", "http://127.0.0.1:99999", "http://10.0.0.5:3000", "http://example.org", "https://127.0.0.1:3000"} {
		_, err := NewManagedChat(&Service{driver: link}, []string{site}, false)
		require.ErrorIs(t, err, Invalid, site)
	}

	isolated := fixture(t)
	_, err = NewManagedChat(isolated.svc, []string{local}, false)
	require.ErrorIs(t, err, Invalid)

	require.False(t, chromeSiteAllowed(ChromeWide, local))
	require.False(t, chromeSiteAllowed(ChromeWide, "http://localhost:8080"))
	require.True(t, chromeSiteAllowed(local, local))
	require.False(t, chromeSiteAllowed(local, "http://127.0.0.1:3001"))
}

func TestLocalSiteCommandsStayOnTheChosenOrigin(t *testing.T) {
	t.Parallel()
	const local = "http://127.0.0.1:3000"
	link := &chromeLink{site: local, done: make(chan struct{})}
	svc := &Service{driver: link}
	for _, target := range []string{"http://127.0.0.1:3001/", "http://localhost:3000/", "https://example.org/", "http://127.0.0.1/"} {
		_, err := svc.Run(t.Context(), Binding{Origin: local}, "call", Command{Action: "open", URL: target})
		require.ErrorIs(t, err, Denied, target)
		require.ErrorContains(t, err, "chrome_outside_site: this chat shares only "+local)
	}
	isolated := fixture(t)
	bound, err := isolated.svc.Bind(t.Context(), Scope{User: 1, Chat: "c", Project: "p", Run: "r", Agent: "orchestrator"}, site, false)
	require.NoError(t, err)
	_, err = isolated.svc.Run(t.Context(), bound, "call", Command{Action: "open", URL: "https://other.invalid/"})
	require.Equal(t, Denied, err)
	wide := &Service{driver: &chromeLink{site: ChromeWide, done: make(chan struct{})}}
	_, err = wide.Run(t.Context(), Binding{Origin: ChromeWide}, "call", Command{Action: "open", URL: local + "/"})
	require.ErrorIs(t, err, Denied)
	require.ErrorContains(t, err, "chrome_local_not_shared")
	_, err = wide.Run(t.Context(), Binding{Origin: ChromeWide}, "call", Command{Action: "open", URL: "http://192.168.1.20:3000/"})
	require.Equal(t, Denied, err)
}
