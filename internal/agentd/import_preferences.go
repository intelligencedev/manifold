package agentd

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/google/uuid"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/secrets"
)

const legacyAAD = "manifold:desktop-settings:legacy:v1"

// Only the launch reader chooses the source. A request cannot name a file,
// supply new policy values or grant the browser additional permissions.
type legacyPreferences struct {
	level     string
	path      string
	digest    [sha256.Size]byte
	ticket    string
	chrome    chromePreferences
	execution executionPreferences
}

type importStatus struct {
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
	if d.current.Imported || cfg.ConfigDigest == ([sha256.Size]byte{}) ||
		(cfg.ConfigPath != filepath.Join(d.dir, "config.yaml") && cfg.ConfigPath != filepath.Join(d.dir, "config.yml")) {
		return
	}
	mode := cfg.Exec.Sandbox.Resolution
	if mode.Source == config.SandboxSourceFlag || mode.Source == config.SandboxSourceEnv {
		return
	}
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
	if p.chrome.valid() && p.execution.valid() {
		d.legacy = p
	}
}

// Later saves in the same session always take precedence over the import.
func (d *desktopSettings) importSummary() importStatus {
	state := importStatus{Revision: d.current.Revision, Imported: d.current.Imported}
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
	f, err := os.OpenRoot(d.dir)
	if err != nil {
		return errSetupRead
	}
	defer f.Close()
	name := filepath.Base(p.path)
	info, err := f.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 256<<10 {
		return errStaleRevision
	}
	file, err := f.Open(name)
	if err != nil {
		return errSetupRead
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, (256<<10)+1))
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
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Revision == nil || input.Ticket == "" {
			writeError(w, 400, errSetupInvalid)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
		return
	}
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if input.Revision != nil {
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
