package agentd

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"manifold/internal/config"
	"manifold/internal/credentials"
	"manifold/internal/observability"
)

const (
	settingsName         = "settings.json"
	previousSettingsName = "settings.previous.json"
	pendingSettingsName  = "settings.pending.json"
)

var errMissingProviderKey = errors.New("the saved provider key is missing")

var errStaleRevision = errors.New("Settings changed. Reload before saving again.")

// Access is serialized by app.settingsMu. The active file is the sole commit
// point. The pending record owns staged and retired keys until reconciliation.
type desktopSettings struct {
	dir          string
	keys         PrimaryCredentialStore
	write        func(string, []byte) error
	current      settingsDocument
	managed      atomic.Bool
	legacy       *legacyPreferences
	launchLimits legacyPreferences
	chooseLegacy func() (string, error)
	picking      bool
}

type settingsDocument struct {
	Tuning         *launchTuning             `json:"tuning,omitempty"`
	Ranking        *rankingPreferences       `json:"ranking,omitempty"`
	Summary        *summaryPreferences       `json:"summary,omitempty"`
	Runtime        config.RuntimePreferences `json:"runtime,omitzero"`
	Prompts        *promptPreferences        `json:"prompts,omitempty"`
	Decisions      *config.DecisionsConfig   `json:"decisions,omitempty"`
	Memory         *config.MemoryPreferences `json:"memoryPreferences,omitempty"`
	Prices         []observability.PriceRule `json:"prices,omitzero"`
	Connections    []savedConnection         `json:"connections,omitzero"`
	LogLevel       string                    `json:"logLevel,omitempty"`
	LegacySnapshot string                    `json:"legacySnapshot,omitempty"`
	Chrome         *chromePreferences        `json:"chrome,omitempty"`
	Speech         *config.TTSConfig         `json:"speech,omitempty"`
	Transcription  *config.STTConfig         `json:"transcription,omitempty"`
	Realtime       *config.RealtimeConfig    `json:"realtime,omitempty"`
	Embedding      embeddingPreferences      `json:"embedding,omitzero"`
	Execution      executionPreferences      `json:"execution,omitzero"`
	Disconnected   bool                      `json:"disconnected,omitempty"`
	BeforeSetup    bool                      `json:"beforeSetup,omitempty"`
	Version        int                       `json:"schemaVersion"`
	Revision       uint64                    `json:"revision"`
	Imported       bool                      `json:"imported"`
	Primary        verifiedProvider          `json:"primary"`
}

// Persisted revisions compare content, including any nested engine options.
// A read after a late sync failure always allocates fresh pointers.
func (doc settingsDocument) equal(other settingsDocument) bool {
	return reflect.DeepEqual(doc, other)
}

type verifiedProvider struct {
	Provider   string    `json:"provider"`
	Endpoint   string    `json:"endpoint"`
	Model      string    `json:"model"`
	VerifiedAt time.Time `json:"verifiedAt"`
	KeyID      string    `json:"keyId,omitempty"`
	OptionsID  string    `json:"optionsId,omitempty"`
}

// An edited endpoint must never silently inherit the old key. The credential
// store authenticates the reference as associated data.
func (p verifiedProvider) reference() string {
	if p.KeyID == "" {
		return ""
	}
	return fmt.Sprintf("provider-v1-%x", sha256.Sum256([]byte(p.Provider+"\x00"+p.Endpoint+"\x00"+p.KeyID)))
}

func (p verifiedProvider) optionsReference() string {
	if p.OptionsID == "" {
		return ""
	}
	return fmt.Sprintf("options-v1-%x", sha256.Sum256([]byte(p.Provider+"\x00"+p.Endpoint+"\x00"+p.OptionsID)))
}

func (p verifiedProvider) valid() bool {
	if p.OptionsID != "" && uuid.Validate(p.OptionsID) != nil {
		return false
	}
	pd, ok := config.ProviderDefaults(p.Provider)
	if !ok || pd.Value != p.Provider || p.VerifiedAt.IsZero() || strings.TrimSpace(p.Model) == "" || len(p.Model) > 256 || strings.ContainsAny(p.Model, "\r\n\x00") {
		return false
	}
	if p.KeyID != "" && uuid.Validate(p.KeyID) != nil {
		return false
	}
	return validateSetupEndpoint(pd, p.Endpoint, p.KeyID) == nil
}

type settingsIntent struct {
	Staged  verifiedProvider  `json:"staged"`
	Retired *verifiedProvider `json:"retired,omitempty"`
}

func (d *desktopSettings) read(name string, out any) (bool, error) {
	path := filepath.Join(d.dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return false, errSetupInvalid
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false, errSetupRead
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if decoder.Decode(out) != nil || decoder.Decode(new(any)) != io.EOF {
		return false, errSetupInvalid
	}
	return true, nil
}

func (d *desktopSettings) document(name string) (settingsDocument, error) {
	var doc settingsDocument
	found, err := d.read(name, &doc)
	if err != nil || !found {
		return settingsDocument{}, err
	}
	// Built-in Supertonic / born TTS was removed in favor of an external
	// OpenAI-compatible speech service. Normalize legacy saved engine values
	// before validation so existing profiles keep loading cleanly.
	if doc.Speech != nil && (doc.Speech.Engine == "" || doc.Speech.Engine == "born" || doc.Speech.Engine == "supertonic") {
		doc.Speech.Engine = "openai"
		doc.Speech.ModelDir = ""
		doc.Speech.TotalSteps = 0
		doc.Speech.Speed = 0
	}
	if doc.Version != 1 || doc.Revision == 0 || !doc.validExecution() || !doc.validImport() || !doc.validRealtime() {
		return settingsDocument{}, errSetupInvalid
	}
	// Code QA was removed. Forget its saved panel; the next save drops it.
	doc.Runtime.RetiredCodeQA = nil
	return doc, nil
}

func (d *desktopSettings) save(name string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if len(b) >= 1<<20 {
		return errSetupInvalid
	}
	return d.write(filepath.Join(d.dir, name), append(b, '\n'))
}

func (d *desktopSettings) reconcile(current, previous settingsDocument) error {
	var intent settingsIntent
	found, err := d.read(pendingSettingsName, &intent)
	if err != nil || !found {
		return err
	}
	for _, p := range []*verifiedProvider{&intent.Staged, intent.Retired} {
		if p == nil {
			continue
		}
		if !p.valid() {
			return errSetupInvalid
		}
		for _, ref := range []string{p.reference(), p.optionsReference()} {
			if ref != "" && ref != current.Primary.reference() && ref != previous.Primary.reference() && ref != current.Primary.optionsReference() && ref != previous.Primary.optionsReference() {
				if err := d.keys.DeleteCredential(ref); err != nil {
					return errSetupRestore
				}
			}
		}
	}
	return os.Remove(filepath.Join(d.dir, pendingSettingsName))
}

func (d *desktopSettings) load() (settingsDocument, settingsDocument, error) {
	active, err := d.document(settingsName)
	if err != nil {
		return settingsDocument{}, settingsDocument{}, err
	}
	prior, err := d.document(previousSettingsName)
	if err != nil || prior.Revision > active.Revision {
		return settingsDocument{}, settingsDocument{}, errSetupInvalid
	}
	return active, prior, d.reconcile(active, prior)
}

// restoreForStartup allows repair only for a validated document whose
// referenced key is absent. Never fall back to another provider or key.
func (d *desktopSettings) restoreForStartup(cfg *config.Config) error {
	err := d.restore(cfg)
	if !errors.Is(err, errMissingProviderKey) {
		return err
	}
	cfg.LLMClient = config.LLMClientConfig{Disconnected: true}
	cfg.Summary.LLMClient = cfg.LLMClient
	d.managed.Store(true)
	return nil
}

func (d *desktopSettings) restore(cfg *config.Config) error {
	active, _, err := d.load()
	if err != nil {
		return err
	}
	if active.Revision == 0 {
		return nil
	}
	if err := cfg.ApplyRuntime(active.Runtime); err != nil {
		return errSetupInvalid
	}
	if active.Tuning != nil {
		if err := active.Tuning.apply(cfg); err != nil {
			return err
		}
	}
	if active.Ranking != nil {
		cfg.Reranking = active.Ranking.config()
	}
	if active.Prompts != nil {
		active.Prompts.apply(cfg)
	}
	if active.Decisions != nil {
		cfg.Decisions = *active.Decisions
	}
	if active.Memory != nil {
		if err := restoreMemory(cfg, *active.Memory); err != nil {
			return errSetupInvalid
		}
	}
	if active.LogLevel != "" {
		cfg.LogLevel = active.LogLevel
	}
	if active.Speech != nil {
		cfg.TTS = *active.Speech
	}
	if active.Transcription != nil {
		cfg.STT = *active.Transcription
	}
	if active.Realtime != nil {
		cfg.Realtime = *active.Realtime
	}
	if active.Embedding.Endpoint != "" {
		instructions := cfg.Embedding.Instructions
		cfg.Embedding = active.Embedding.config()
		cfg.Embedding.Instructions = instructions
	}
	if next := active.Execution; next.Sandbox != "" {
		if _, err := config.ApplySandboxModeOverride(&cfg.Exec, next.Sandbox, config.SandboxSourceDesktop); err != nil {
			return errSetupInvalid
		}
		cfg.MaxSteps = next.MaxSteps
		if next.MaxToolParallelism != nil {
			cfg.MaxToolParallelism = *next.MaxToolParallelism
		}
	}
	if active.BeforeSetup {
		if active.Disconnected {
			cfg.LLMClient = config.LLMClientConfig{Disconnected: true}
			if cfg.Summary.APIKeySecret == "" {
				cfg.Summary.LLMClient = cfg.LLMClient
			}
			d.managed.Store(true)
		}
		if active.Summary != nil {
			active.Summary.apply(cfg)
		}
		d.current = active
		return nil
	}
	p := active.Primary
	client := config.LLMClientConfig{Provider: p.Provider}
	client.SetActiveBaseURL(p.Endpoint)
	client.SetActiveModel(p.Model)
	pd, _ := config.ProviderDefaults(p.Provider)
	if pd.Backend == "openai" {
		client.OpenAI.API = pd.API
	}
	if ref := p.optionsReference(); ref != "" {
		sealed, ok, err := d.keys.LoadCredential(ref)
		var options providerOptions
		if err != nil || !ok || sealed.Kind != credentials.KindProviderOptions || json.Unmarshal([]byte(sealed.Options), &options) != nil || options.apply(&client) != nil {
			return errSetupRead
		}
	}
	key := ""
	if ref := p.reference(); ref != "" {
		var found bool
		key, found, err = d.keys.Load(ref)
		if err != nil {
			return errSetupRead
		}
		if !found {
			d.current = active
			return errMissingProviderKey
		}
	}
	client.SetActiveAPIKey(key)
	inherits := sameProviderEndpoint(cfg.Summary.LLMClient, cfg.LLMClient) && cfg.Summary.LLMClient.ActiveModel() == cfg.LLMClient.ActiveModel()
	cfg.LLMClient = client
	if p.OptionsID == "" {
		applyProviderDefaultExtraParams(cfg, p.Provider)
	}
	if cfg.Summary.APIKeySecret == "" && (cfg.Summary.LLMClient.Provider == "" || inherits) {
		seedDependentLLMClients(cfg)
	}
	if active.Summary != nil {
		active.Summary.apply(cfg)
	}
	d.current = active
	d.managed.Store(true)
	return nil
}

func (d *desktopSettings) commit(expected uint64, client config.LLMClientConfig) error {
	return d.commitOptions(expected, client, nil)
}

func (d *desktopSettings) commitOptions(expected uint64, client config.LLMClientConfig, options *providerOptions) error {
	active, previous, err := d.load()
	if err != nil {
		return err
	}
	if !active.equal(d.current) || active.Revision != expected || expected == ^uint64(0) {
		return errStaleRevision
	}
	p := verifiedProvider{Provider: client.Provider, Model: client.ActiveModel(), Endpoint: client.ActiveBaseURL(), VerifiedAt: time.Now().UTC()}
	if client.ActiveAPIKey() != "" {
		p.KeyID = uuid.NewString()
	}
	if options != nil {
		if active.Primary.Provider != client.Provider || active.Primary.Endpoint != client.ActiveBaseURL() || active.Primary.Model != client.ActiveModel() {
			return errStaleRevision
		}
		p.OptionsID = uuid.NewString()
		p.VerifiedAt = active.Primary.VerifiedAt
	}
	if !p.valid() {
		return errSetupInvalid
	}
	next := active
	next.Version, next.Revision = 1, expected+1
	next.Primary = p
	next.BeforeSetup, next.Disconnected = false, false
	intent := settingsIntent{Staged: p}
	if previous.Revision != 0 && !previous.BeforeSetup {
		intent.Retired = &previous.Primary
	}
	if err := d.save(pendingSettingsName, intent); err != nil {
		return err
	}
	if p.KeyID != "" {
		if err := d.keys.Save(p.reference(), client.ActiveAPIKey()); err != nil {
			return errSetupSave
		}
	}
	if options != nil {
		raw, err := json.Marshal(options)
		if err != nil {
			return err
		}
		sealed := credentials.Credential{Kind: credentials.KindProviderOptions, Options: string(raw)}
		if err := d.keys.SaveCredential(p.optionsReference(), sealed); err != nil {
			return errSetupSave
		}
	}
	return d.publish(active, next)
}

func (d *desktopSettings) publish(active, next settingsDocument) error {
	if active.Revision != 0 {
		if err := d.save(previousSettingsName, active); err != nil {
			return err
		}
	}
	if err := d.save(settingsName, next); err != nil {
		// A sync failure can arrive after the replacement. Verify which revision
		// is visible before deciding whether the staged credential may be retired.
		visible, readErr := d.document(settingsName)
		if readErr != nil || !visible.equal(next) {
			return err
		}
	}
	d.current = next
	d.managed.Store(next.Primary.Provider != "" || next.Disconnected)
	// A failed cleanup keeps its journal. The next load retries it before any
	// further publication, without invalidating the just-committed revision.
	_ = d.reconcile(next, active)
	return nil
}
