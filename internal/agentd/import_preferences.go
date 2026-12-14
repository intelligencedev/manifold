package agentd

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"path/filepath"
	"slices"

	"github.com/google/uuid"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/secrets"
)

const legacyAAD = "manifold:desktop-settings:legacy:v1"

// Only the launch reader or the native picker chooses the source. A request cannot name a file,
// supply new policy values or grant the browser additional permissions.
type legacyPreferences struct {
	budgets   legacyBudgets
	level     string
	path      string
	digest    [sha256.Size]byte
	ticket    string
	chrome    chromePreferences
	execution executionPreferences
}

type importStatus struct {
	Budgets            bool   `json:"budgets,omitempty"`
	CanChoose          bool   `json:"canChoose,omitempty"`
	LogLevel           string `json:"logLevel,omitempty"`
	MaxToolParallelism *int   `json:"maxToolParallelism,omitempty"`
	Available          bool   `json:"available"`
	Imported           bool   `json:"imported"`
	Revision           uint64 `json:"revision"`
	Ticket             string `json:"ticket,omitempty"`
	Chrome             bool   `json:"chrome"`
	Sites              int    `json:"sites"`
	Drafts             bool   `json:"drafts"`
	Sandbox            string `json:"sandbox,omitempty"`
	MaxSteps           int    `json:"maxSteps"`
}

func (doc settingsDocument) validImport() bool {
	if !doc.Imported {
		return doc.LegacySnapshot == ""
	}
	codec, err := secrets.ProfileCodec()
	if err != nil || !codec.IsSealed(doc.LegacySnapshot) {
		return false
	}
	_, err = codec.OpenString(doc.LegacySnapshot, legacyAAD)
	return err == nil
}

func (d *desktopSettings) prepareImport(cfg *config.Config) {
	if d == nil {
		return
	}
	d.legacy = nil
	mode := cfg.Exec.Sandbox.Resolution
	c := cfg.Browser
	p := &legacyPreferences{
		path: cfg.ConfigPath, digest: cfg.ConfigDigest, ticket: uuid.NewString(),
		chrome: chromePreferences{
			Enabled:    c.DesktopChrome,
			Restricted: len(c.Chrome.Origins) > 0,
			Origins:    slices.Clone(c.Chrome.Origins),
			Drafts:     c.DesktopChrome && c.ConnectedWrites && c.Chrome.Drafts,
		},
		execution: executionPreferences{MaxSteps: cfg.MaxSteps, MaxToolParallelism: new(max(0, cfg.MaxToolParallelism)), Sandbox: mode.Mode.String()},
	}
	if d.current.Chrome != nil {
		p.chrome = *d.current.Chrome
	}
	if d.current.Execution.valid() {
		p.execution = d.current.Execution
	}
	if validLogLevel(cfg.LogLevel) {
		p.level = cfg.LogLevel
	}
	d.launchLimits = *p
	if d.current.Imported || cfg.ConfigDigest == ([sha256.Size]byte{}) ||
		(cfg.ConfigPath != filepath.Join(d.dir, "config.yaml") && cfg.ConfigPath != filepath.Join(d.dir, "config.yml")) {
		return
	}
	if mode.Source == config.SandboxSourceFlag || mode.Source == config.SandboxSourceEnv {
		return
	}
	raw, err := readLegacy(p.path)
	if err != nil || sha256.Sum256(raw) != p.digest || bytes.Contains(raw, []byte("${")) {
		return
	}
	var data legacyLimits
	if !decodeLegacy(raw, &data) {
		return
	}
	p.budgets = data.Budgets
	if p.chrome.valid() && p.execution.valid() {
		d.legacy = p
	}
}

// Later saves in the same session always take precedence over the import.
func (d *desktopSettings) importSummary() importStatus {
	state := importStatus{CanChoose: d.chooseLegacy != nil && !d.current.Imported, Revision: d.current.Revision, Imported: d.current.Imported}
	p := d.legacy
	if p == nil || state.Imported {
		return state
	}
	c, e := p.chrome, p.execution
	if d.current.Chrome != nil {
		c = *d.current.Chrome
	}
	if d.current.Execution.valid() {
		e = d.current.Execution
	}
	state.Available, state.Ticket = true, p.ticket
	state.Budgets = p.budgets != (legacyBudgets{})
	state.Chrome, state.Sites, state.Drafts = c.Enabled, len(c.Origins), c.Drafts
	state.Sandbox, state.MaxSteps = e.Sandbox, e.MaxSteps
	state.LogLevel = firstNonEmptyTrimmed(d.current.LogLevel, p.level)
	state.MaxToolParallelism = e.MaxToolParallelism
	return state
}

func (d *desktopSettings) importLegacy(revision uint64, ticket string) error {
	p := d.legacy
	if p == nil || ticket != p.ticket {
		return errStaleRevision
	}
	if d.current.Imported {
		return nil
	}
	if d.current.Revision != revision {
		return errStaleRevision
	}
	raw, err := readLegacy(p.path)
	if err != nil || sha256.Sum256(raw) != p.digest {
		return errStaleRevision
	}
	codec, err := secrets.ProfileCodec()
	if err != nil || codec.IsSealed(string(raw)) {
		return errSetupRead
	}
	snapshot, err := codec.SealString(string(raw), legacyAAD)
	if err != nil {
		return errSetupRead
	}
	return d.commitPreferences(revision, func(doc *settingsDocument) {
		if doc.Chrome == nil {
			doc.Chrome = &p.chrome
		}
		if !doc.Execution.valid() {
			doc.Execution = p.execution
		}
		if doc.LogLevel == "" {
			doc.LogLevel = p.level
		}
		p.budgets.merge(doc)
		doc.LegacySnapshot = snapshot
		doc.Imported = true
	})
}

func (a *app) importPreferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	d := a.desktopSettings
	if !desktopauth.Verified(r) || !a.singleUser || d == nil || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", 403)
		return
	}
	var input struct {
		Revision *uint64 `json:"revision"`
		Ticket   string  `json:"ticket"`
		Choose   bool    `json:"choose"`
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Revision == nil || input.Choose == (input.Ticket != "") {
			writeError(w, 400, errSetupInvalid)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
		return
	}
	if input.Choose {
		if err := a.pickLegacy(r.Context(), *input.Revision); err != nil {
			if errors.Is(err, errStaleRevision) {
				writeError(w, 409, errStaleRevision)
			} else {
				writeError(w, 400, errSetupInvalid)
			}
			return
		}
	}
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if input.Revision != nil && !input.Choose {
		err := d.importLegacy(*input.Revision, input.Ticket)
		if errors.Is(err, errStaleRevision) {
			writeError(w, 409, errStaleRevision)
			return
		}
		if err != nil {
			writeError(w, 500, errSetupRead)
			return
		}
	}
	writeJSON(w, 200, d.importSummary())
}
