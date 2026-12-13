package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestBrowserRoutesDefaultOff(t *testing.T) {
	var c Config
	require.Zero(t, c.Browser)
	require.NoError(t, yaml.Unmarshal([]byte("browser: {chrome: {enabled: true}}"), &c))
	require.False(t, c.Browser.AllowsRoute("chrome"))
	c.Browser.Enabled = true
	require.True(t, c.Browser.AllowsRoute("chrome"))
	for _, r := range []string{"headless", "safari", "other"} {
		require.False(t, c.Browser.AllowsRoute(r))
	}
	require.False(t, c.Browser.ConnectedWrites || c.Browser.VisualActions)
}

func TestBrowserDesktopChromeOptIn(t *testing.T) {
	c := BrowserConfig{DesktopChrome: true, Headless: BrowserRoute{Enabled: true}, Safari: BrowserRoute{Enabled: true}}
	require.True(t, c.AllowsRoute("chrome"))
	require.False(t, c.AllowsRoute("headless"))
	require.False(t, c.AllowsRoute("safari"))
	b, err := yaml.Marshal(c)
	require.NoError(t, err)
	var loaded BrowserConfig
	require.NoError(t, yaml.Unmarshal(b, &loaded))
	require.False(t, loaded.AllowsRoute("chrome"))
}

func TestDesktopChromeDisabledInConfig(t *testing.T) {
	for text, disabled := range map[string]bool{"{}": false, "browser: {enabled: false}": true, "browser: {enabled: true, chrome: {enabled: false}}": true, "browser: {chrome: {origins: [https://shop.test]}}": false} {
		var c Config
		path := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(path, []byte(text), 0600))
		require.NoError(t, loadMainConfig(path, &c))
		require.Equal(t, disabled, c.Browser.ChromeExplicitlyDisabled)
	}
}
