package config

import (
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
