package agentd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"manifold/internal/browser"
	"manifold/internal/config"
	"manifold/internal/desktopauth"
)

// This launch preference can only narrow what the extension may request.
// Pairing, site permissions and grants are never copied into settings.
type chromePreferences struct {
	Enabled    bool     `json:"enabled"`
	Restricted bool     `json:"restricted"`
	Origins    []string `json:"origins"`
	Drafts     bool     `json:"drafts"`
}

func (p chromePreferences) valid() bool {
	if p.Restricted != (len(p.Origins) > 0) || len(p.Origins) > 64 || p.Drafts && !p.Enabled {
		return false
	}
	for i, site := range p.Origins {
		if !browser.ValidChromeOrigin(site) || slices.Contains(p.Origins[:i], site) {
			return false
		}
	}
	return true
}

func (d *desktopSettings) applyChrome(cfg *config.Config, opts ServerOptions) {
	if d == nil || d.current.Chrome == nil || !opts.SingleUser {
		return
	}
	p := d.current.Chrome
	b := &cfg.Browser
	b.DesktopChrome = p.Enabled && opts.LoopbackOnly && opts.AccessToken != ""
	// Never fall through to the older master switch if desktop pairing is off.
	b.Chrome.Enabled = false
	b.ChromeExplicitlyDisabled = !p.Enabled
	b.Chrome.Origins = slices.Clone(p.Origins)
	b.Chrome.Drafts = p.Drafts
	b.ConnectedWrites = p.Drafts
}

type chromePreferenceStatus struct {
	Revision uint64            `json:"revision"`
	Active   chromePreferences `json:"active"`
	Next     chromePreferences `json:"next"`
}

func (a *app) chromePreferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	d := a.desktopSettings
	if !desktopauth.Verified(r) || !a.singleUser || r.Header.Get("Sec-Fetch-Site") == "cross-site" || d == nil {
		http.Error(w, "Desktop access required", 403)
		return
	}
	var next chromePreferences
	var revision uint64
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var input struct {
			Revision *uint64 `json:"revision"`
			Next     struct {
				Enabled    *bool     `json:"enabled"`
				Restricted *bool     `json:"restricted"`
				Origins    *[]string `json:"origins"`
				Drafts     *bool     `json:"drafts"`
			} `json:"next"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 20<<10))
		dec.DisallowUnknownFields()
		p := &input.Next
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Revision == nil || p.Enabled == nil || p.Restricted == nil || p.Drafts == nil || p.Origins == nil {
			writeError(w, 400, errSetupInvalid)
			return
		}
		revision = *input.Revision
		next = chromePreferences{Enabled: *p.Enabled, Restricted: *p.Restricted, Origins: *p.Origins, Drafts: *p.Drafts}
		if !next.valid() {
			writeError(w, 400, errors.New("check the list of exact HTTPS sites or local addresses and draft settings"))
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(405)
		return
	}
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if r.Method == http.MethodPut {
		err := d.commitPreferences(revision, func(doc *settingsDocument) { doc.Chrome = &next })
		if errors.Is(err, errStaleRevision) {
			writeError(w, 409, err)
			return
		}
		if err != nil {
			writeError(w, 500, errSetupInvalid)
			return
		}
	}
	c := a.cfg.Browser
	active := chromePreferences{Enabled: c.AllowsRoute("chrome"), Restricted: len(c.Chrome.Origins) > 0, Origins: append([]string{}, c.Chrome.Origins...), Drafts: c.AllowsRoute("chrome") && c.Chrome.Drafts && c.ConnectedWrites}
	saved := active
	if d.current.Chrome != nil {
		saved = *d.current.Chrome
	}
	writeJSON(w, 200, chromePreferenceStatus{Revision: d.current.Revision, Active: active, Next: saved})
}
