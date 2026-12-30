package agentd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/observability"
)

// These settings are frozen together at launch. Zero steps explicitly means
// unbounded. An empty sandbox only occurs in older, provider-only documents.
type executionPreferences struct {
	// Older documents leave the configured limit unchanged. Zero explicitly
	// lets every independent call in a step run concurrently.
	MaxToolParallelism *int   `json:"maxToolParallelism,omitempty"`
	MaxSteps           int    `json:"maxSteps"`
	Sandbox            string `json:"sandbox"`
}

// UnmarshalJSON distinguishes an explicit unlimited run from a missing limit.
// Provider-only documents omit the entire execution object.
func (p *executionPreferences) UnmarshalJSON(data []byte) error {
	var fields struct {
		MaxToolParallelism *int   `json:"maxToolParallelism"`
		MaxSteps           *int   `json:"maxSteps"`
		Sandbox            string `json:"sandbox"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&fields) != nil || fields.MaxSteps == nil {
		return errSetupInvalid
	}
	next := executionPreferences{MaxSteps: *fields.MaxSteps, Sandbox: fields.Sandbox, MaxToolParallelism: fields.MaxToolParallelism}
	if !next.valid() {
		return errSetupInvalid
	}
	*p = next
	return nil
}

func (p executionPreferences) valid() bool {
	mode, err := config.ParseSandboxMode(p.Sandbox)
	return err == nil && mode.String() == p.Sandbox && p.Sandbox != "" && p.MaxSteps >= 0 && (p.MaxToolParallelism == nil || *p.MaxToolParallelism >= 0)
}

func (doc settingsDocument) validExecution() bool {
	if _, err := observability.CompilePrices(doc.Prices); err != nil {
		return false
	}
	if !validConnections(doc.Connections) {
		return false
	}
	if doc.LogLevel != "" && !validLogLevel(doc.LogLevel) {
		return false
	}
	if doc.Tuning != nil && doc.Tuning.apply(&config.Config{}) != nil || doc.Ranking != nil && !doc.Ranking.valid() {
		return false
	}
	if doc.Summary != nil && !doc.Summary.valid() {
		return false
	}
	if !validRuntime(doc.Runtime) {
		return false
	}
	if doc.Prompts != nil && !doc.Prompts.valid() {
		return false
	}
	if doc.Decisions != nil && !validDecisions(*doc.Decisions) {
		return false
	}
	if !validMemoryPreferences(doc.Memory) || !doc.validSpeech() || !doc.validRealtime() || doc.Chrome != nil && !doc.Chrome.valid() {
		return false
	}
	if doc.Embedding != (embeddingPreferences{}) && !doc.Embedding.valid() {
		return false
	}
	if doc.Execution != (executionPreferences{}) && !doc.Execution.valid() {
		return false
	}
	if !doc.BeforeSetup {
		return !doc.Disconnected && doc.Primary.valid()
	}
	// A pre-onboarding revision must have a reason to exist.
	return doc.Primary == (verifiedProvider{}) && (doc.Disconnected ||
		doc.LogLevel != "" || doc.Execution.valid() || doc.Embedding.Endpoint != "" ||
		doc.Tuning != nil || doc.Ranking != nil || doc.Summary != nil || doc.Runtime != (config.RuntimePreferences{}) || doc.Prompts != nil || doc.Decisions != nil || doc.Memory != nil || doc.Prices != nil || doc.Connections != nil || doc.Speech != nil || doc.Transcription != nil || doc.Realtime != nil || doc.Chrome != nil)
}

func (d *desktopSettings) commitExecution(expected uint64, prefs executionPreferences) error {
	if !prefs.valid() {
		return errSetupInvalid
	}
	return d.commitPreferences(expected, func(doc *settingsDocument) { doc.Execution = prefs })
}

// Preferences share a revision and rollback generation with the primary provider.
func (d *desktopSettings) commitPreferences(expected uint64, edit func(*settingsDocument)) error {
	active, previous, err := d.load()
	if err != nil {
		return err
	}
	if !active.equal(d.current) || expected == ^uint64(0) {
		return errStaleRevision
	}
	next := active
	edit(&next)
	if active.Revision == expected+1 && active.equal(next) {
		return nil
	}
	if active.Revision != expected {
		return errStaleRevision
	}
	if active.equal(next) {
		return nil
	}
	next.Version = 1
	next.Revision++

	next.BeforeSetup = next.Primary.Provider == ""
	// Apply the same invariants as startup before touching the rollback journal.
	if !next.validExecution() || !next.validImport() {
		return errSetupInvalid
	}
	// Only a displaced rollback revision can own credentials we may retire.
	if previous.Primary.Provider != "" {
		// After disconnect there is no staged key. The displaced rollback
		// credential is the only reference the journal needs to reconcile.
		staged := active.Primary
		if active.Disconnected {
			staged = previous.Primary
		}
		if err := d.save(pendingSettingsName, settingsIntent{Staged: staged, Retired: &previous.Primary}); err != nil {
			return err
		}
	}
	return d.publish(active, next)
}

type executionStatus struct {
	Revision uint64               `json:"revision"`
	Active   executionPreferences `json:"active"`
	Next     executionPreferences `json:"next"`
}

func (a *app) executionSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !desktopauth.Verified(r) || !a.singleUser || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return
	}
	var next executionPreferences
	var revision uint64
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var input struct {
			MaxToolParallelism *int    `json:"maxToolParallelism"`
			Revision           *uint64 `json:"revision"`
			MaxSteps           *int    `json:"maxSteps"`
			Sandbox            string  `json:"sandbox"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || input.MaxSteps == nil || input.Revision == nil {
			writeError(w, http.StatusBadRequest, errSetupInvalid)
			return
		}
		revision = *input.Revision
		next = executionPreferences{MaxSteps: *input.MaxSteps, Sandbox: input.Sandbox, MaxToolParallelism: input.MaxToolParallelism}
		if !next.valid() {
			writeError(w, http.StatusBadRequest, errSetupInvalid)
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	state, err := a.executionSnapshot(revision, next)
	switch {
	case errors.Is(err, errStaleRevision):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusInternalServerError, errors.New("Cannot access execution settings. Check storage and retry."))
	default:
		writeJSON(w, http.StatusOK, state)
	}
}

func (a *app) executionSnapshot(revision uint64, next executionPreferences) (executionStatus, error) {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	d := a.desktopSettings
	if d == nil {
		return executionStatus{}, errSetupInvalid
	}
	if next.Sandbox != "" {
		if next.MaxToolParallelism == nil {
			next.MaxToolParallelism = d.current.Execution.MaxToolParallelism
		}
		if err := d.commitExecution(revision, next); err != nil {
			return executionStatus{}, err
		}
	}
	state := executionStatus{
		Revision: d.current.Revision,
		Next:     d.current.Execution,
		Active: executionPreferences{
			MaxSteps:           a.cfg.MaxSteps,
			MaxToolParallelism: new(max(0, a.cfg.MaxToolParallelism)),
			Sandbox:            a.cfg.Exec.Sandbox.EffectiveMode().String(),
		},
	}
	if state.Next.MaxToolParallelism == nil {
		state.Next.MaxToolParallelism = state.Active.MaxToolParallelism
	}
	if state.Next.Sandbox == "" {
		state.Next = state.Active
	}
	return state, nil
}
