package browser

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	chromebundle "manifold/extensions/browser"

	"github.com/stretchr/testify/require"
)

func TestChromeManifestMatchesPairingAuthority(t *testing.T) {
	t.Parallel()
	dir, err := chromebundle.Install(t.TempDir())
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	require.NoError(t, err)
	var manifest struct {
		Key           []byte
		Version       string
		Format        int `json:"manifest_version"`
		Permissions   []string
		OptionalHosts []string `json:"optional_host_permissions"`
		Incognito     string
		CSP           struct {
			Pages string `json:"extension_pages"`
		} `json:"content_security_policy"`
	}
	require.NoError(t, json.Unmarshal(raw, &manifest))
	require.Equal(t, 3, manifest.Format)
	require.Equal(t, chromebundle.Version(), manifest.Version)
	require.ElementsMatch(t, []string{"activeTab", "scripting", "tabGroups"}, manifest.Permissions)
	require.Equal(t, []string{"https://*/*", "http://127.0.0.1/*", "http://localhost/*"}, manifest.OptionalHosts)
	require.Equal(t, "not_allowed", manifest.Incognito)
	require.Equal(t, "script-src 'self'; object-src 'none'; connect-src ws://127.0.0.1:*", manifest.CSP.Pages)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	for _, key := range []string{"host_permissions", "optional_permissions", "externally_connectable", "content_scripts", "web_accessible_resources"} {
		require.NotContains(t, fields, key)
	}
	digest := sha256.Sum256(manifest.Key)
	id := make([]byte, 0, 32)
	for _, b := range digest[:16] {
		id = append(id, 'a'+(b>>4), 'a'+(b&15))
	}
	require.Equal(t, extensionOrigin, "chrome-extension://"+string(id))
}
