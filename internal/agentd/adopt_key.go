package agentd

import (
	"crypto/sha256"
	"net"
	"net/url"
	"path/filepath"
	"strings"

	"manifold/internal/config"
)

// The only eligible source is the previous desktop profile at launch.
// Selecting another YAML file must never make a key available for reuse.
// Do not put arbitrary legacy URLs (which may include credentials) on the wire.
func (d *desktopSettings) offersLegacyKey(client config.LLMClientConfig) bool {
	if d == nil || d.managed.Load() || d.keys == nil {
		return false
	}
	source := d.launchLimits
	if source.digest == ([sha256.Size]byte{}) || (source.path != filepath.Join(d.dir, "config.yaml") && source.path != filepath.Join(d.dir, "config.yml")) {
		return false
	}
	pd, ok := config.ProviderDefaults(client.Provider)
	endpoint, key := client.ActiveBaseURL(), client.ActiveAPIKey()
	if !ok || pd.Auth == "oauth" || key == "" || client.ActiveModel() == "" || validateSetupEndpoint(pd, endpoint, key) != nil {
		return false
	}
	if pd.BaseURL != "" && endpoint == pd.BaseURL {
		return true
	}
	u, err := url.Parse(endpoint)
	if err != nil || !(strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback()) {
		return false
	}
	switch u.EscapedPath() {
	case "", "/", "/v1", "/v1/":
		return true
	default:
		return false
	}
}

// Require explicit consent for this exact destination, the launch file that
// supplied it, and the same profile credential. Nothing is sent on a mismatch.
func (a *app) legacySetupKey(req setupCompleteRequest) (string, error) {
	d := a.desktopSettings
	client := a.cfg.LLMClient
	if !a.singleUser || !d.offersLegacyKey(client) || req.ExpectedRevision != d.current.Revision ||
		req.APIKey != "" || req.OAuth || req.Provider != client.Provider || req.BaseURL != client.ActiveBaseURL() || req.Model != client.ActiveModel() {
		return "", errStaleRevision
	}
	data, err := readLegacy(d.launchLimits.path)
	if err != nil || sha256.Sum256(data) != d.launchLimits.digest {
		return "", errStaleRevision
	}
	key, found, err := d.keys.Load(client.Provider)
	if err != nil || !found || key != client.ActiveAPIKey() {
		return "", errSetupRead
	}
	return key, nil
}
