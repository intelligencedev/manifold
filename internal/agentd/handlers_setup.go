package agentd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	yaml "gopkg.in/yaml.v3"

	"manifold/internal/agentd/onboarding"
	"manifold/internal/config"
	"manifold/internal/credentials"
	"manifold/internal/llm"
	"manifold/internal/providerauth"
	"manifold/internal/signals"
)

var errSetupInvalid = errors.New("existing settings are invalid and were left unchanged")

var errSetupRead = errors.New("cannot read the existing provider credential")

var errSetupSave = errors.New("could not store the provider credential")

var errSetupRestore = errors.New("settings save failed and the previous credential could not be restored")

type setupStatusResponse = onboarding.StatusResponse
type setupCompleteRequest = onboarding.CompleteRequest

func (a *app) setupStatusHandler() http.HandlerFunc {
	return onboarding.StatusHandler(a.setupHandlerDeps())
}

func (a *app) setupCompleteHandler() http.HandlerFunc {
	return onboarding.CompleteHandler(a.setupHandlerDeps())
}

func (a *app) setupHandlerDeps() onboarding.Deps {
	return onboarding.Deps{
		Config:      a.cfg,
		AuthEnabled: a.cfg.Auth.Enabled,
		Desktop:     a.singleUser,
		ListenAddr:  a.listenAddr,
		PublicURL:   a.publicURL,
		Verifying:   a.verifyingSetup.Load,
		Snapshot: func() onboarding.Snapshot {
			a.settingsMu.Lock()
			defer a.settingsMu.Unlock()
			snapshot := *a.cfg
			if !a.singleUser {
				snapshot.ConfigPath = firstNonEmptyTrimmed(snapshot.ConfigPath, findConfigYAMLPath())
			}
			ready := a.hasPrimaryCredential()
			if a.desktopSettings == nil {
				return onboarding.Snapshot{Config: &snapshot, Ready: ready}
			}
			doc := a.desktopSettings.current
			verified := doc.Revision != 0 && !doc.BeforeSetup
			if verified && !ready {
				// Show only the last verified destination, even when the live
				// client is disconnected. No credentials enter the repair draft.
				snapshot.LLMClient = config.LLMClientConfig{Provider: doc.Primary.Provider}
				snapshot.LLMClient.SetActiveBaseURL(doc.Primary.Endpoint)
				snapshot.LLMClient.SetActiveModel(doc.Primary.Model)
			}
			return onboarding.Snapshot{Config: &snapshot, Ready: ready, LegacyKey: a.singleUser && a.desktopSettings.offersLegacyKey(snapshot.LLMClient), Revision: doc.Revision, Verified: verified, Degraded: a.primaryConnection != nil && a.primaryConnection.degraded.Load()}
		},
		ResolveModel:  resolveLLMClientModel,
		RequireUserID: a.requireUserID,
		ApplyComplete: a.applySetupComplete,
		SeedPrompt:    a.seedOnboardingPrompt,
	}
}

func (a *app) applySetupComplete(ctx context.Context, req setupCompleteRequest) error {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		provider = strings.ToLower(strings.TrimSpace(a.cfg.LLMClient.Provider))
	}
	if provider == "" {
		provider = "openai"
	}
	if _, ok := config.ProviderDefaults(provider); !ok {
		return fmt.Errorf("provider must be one of %s", strings.Join(config.KnownProviders(), ", "))
	}
	apiKey := strings.TrimSpace(req.APIKey)
	if req.UseLegacyKey {
		key, err := a.legacySetupKey(req)
		if err != nil {
			return err
		}
		apiKey = key
	}
	isOAuthProvider := providerauth.IsOAuthProvider(provider)
	if req.OAuth && !isOAuthProvider {
		return fmt.Errorf("OAuth is not supported for %s", provider)
	}
	if isOAuthProvider {
		if a.primaryCredentialStore == nil {
			return fmt.Errorf("account sign-in requires the Manifold desktop app")
		}
		credential, found, err := a.primaryCredentialStore.LoadCredential(provider)
		if err != nil {
			return fmt.Errorf("load account credential: %w", err)
		}
		if !found || credential.Kind != credentials.KindOAuth || !credential.Valid() {
			return fmt.Errorf("sign in with the selected account before continuing")
		}
	}

	model := strings.TrimSpace(req.Model)
	baseURL := strings.TrimSpace(req.BaseURL)

	draft := *a.cfg
	draft.LLMClient = cloneSetupLLMClient(a.cfg.LLMClient)
	draft.LLMClient.Provider = provider
	pd, _ := config.ProviderDefaults(provider)
	if a.singleUser {
		if a.desktopSettings != nil {
			// Start fresh so the verified configuration matches what is reloaded.
			draft.LLMClient = config.LLMClientConfig{Provider: provider}
			if req.MemoryEnabled != nil || req.EmbedBaseURL != "" || req.EmbedModel != "" || req.EmbedAPIKey != "" {
				return errors.New("Configure optional memory and embeddings in Settings.")
			}
		}
		model = firstNonEmptyTrimmed(model, pd.Model)
		baseURL = firstNonEmptyTrimmed(baseURL, pd.BaseURL)
		if model == "" || len(model) > 256 || strings.ContainsAny(model, "\r\n\x00") {
			return errors.New("Enter a valid model name.")
		}
		if err := validateSetupEndpoint(pd, baseURL, apiKey); err != nil {
			return err
		}
	}
	if isOAuthProvider || provider != config.NormalizeProvider(a.cfg.LLMClient.Provider) ||
		(baseURL != "" && baseURL != a.cfg.LLMClient.ActiveBaseURL()) {
		draft.LLMClient.SetActiveAPIKey("")
	}
	switch pd.Backend {
	case "anthropic":
		if !isOAuthProvider && apiKey == "" {
			return fmt.Errorf("apiKey is required for %s", provider)
		}
		if !isOAuthProvider {
			draft.LLMClient.Anthropic.APIKey = apiKey
		}
		if model != "" {
			draft.LLMClient.Anthropic.Model = model
		}
		switch {
		case baseURL != "":
			draft.LLMClient.Anthropic.BaseURL = baseURL
		case pd.BaseURL != "":
			draft.LLMClient.Anthropic.BaseURL = pd.BaseURL
		}
	case "google":
		if apiKey == "" {
			return fmt.Errorf("apiKey is required for google")
		}
		draft.LLMClient.Google.APIKey = apiKey
		if model != "" {
			draft.LLMClient.Google.Model = model
		}
		if baseURL != "" {
			draft.LLMClient.Google.BaseURL = baseURL
		}
	default: // openai (openai/local/llamacpp)
		// openai requires a key; local/llamacpp servers usually do not.
		if provider == "openai" && apiKey == "" {
			return fmt.Errorf("apiKey is required for openai")
		}
		// llamacpp has no fixed endpoint; the user must supply one.
		if provider == "llamacpp" && baseURL == "" {
			return fmt.Errorf("baseURL is required for llamacpp")
		}
		if apiKey != "" && !isOAuthProvider {
			draft.LLMClient.OpenAI.APIKey = apiKey
		}
		if model != "" {
			draft.LLMClient.OpenAI.Model = model
		}
		switch {
		case baseURL != "":
			draft.LLMClient.OpenAI.BaseURL = baseURL
		case pd.BaseURL != "":
			draft.LLMClient.OpenAI.BaseURL = pd.BaseURL
		}
		if provider == "local" {
			draft.LLMClient.OpenAI.API = "completions"
		} else if pd.API != "" {
			draft.LLMClient.OpenAI.API = pd.API
		}
	}
	// The provider default can also change the endpoint when the request
	// omits baseURL. Never carry a credential across that boundary.
	if apiKey == "" && draft.LLMClient.ActiveBaseURL() != a.cfg.LLMClient.ActiveBaseURL() {
		draft.LLMClient.SetActiveAPIKey("")
	}
	if !sameProviderEndpoint(draft.LLMClient, a.cfg.LLMClient) && pd.Backend == "openai" {
		draft.LLMClient.OpenAI.ExtraHeaders = nil
	}
	applyProviderDefaultExtraParams(&draft, provider)
	seedDependentLLMClients(&draft)
	if a.desktopSettings != nil {
		if selected := a.desktopSettings.current.Summary; selected != nil {
			selected.apply(&draft)
			if !a.resolveSummarySelection(ctx, &draft) && draft.Summary.Enabled {
				return errSetupInvalid
			}
		} else if a.cfg.Summary.APIKeySecret != "" {
			draft.Summary.LLMClient = a.cfg.Summary.LLMClient
		}
	}

	if req.MemoryEnabled != nil {
		draft.Memory.Enabled = *req.MemoryEnabled
		draft.MemoryConfigured = true
		draft.EvolvingMemory.Enabled = *req.MemoryEnabled
		draft.BeliefMemory.Enabled = *req.MemoryEnabled
		draft.Magma.Enabled = *req.MemoryEnabled
	}

	// Only legacy setup accepts embedding fields. Never borrow the chat key.
	if a.desktopSettings == nil {
		if endpoint := strings.TrimSpace(req.EmbedBaseURL); endpoint != "" && endpoint != draft.Embedding.BaseURL {
			draft.Embedding.BaseURL = endpoint
			draft.Embedding.APIKey = ""
			draft.Embedding.APIKeySecret = ""
		}
		if key := strings.TrimSpace(req.EmbedAPIKey); key != "" {
			draft.Embedding.APIKey = key
			draft.Embedding.APIKeySecret = ""
		}
		if strings.TrimSpace(req.EmbedModel) != "" {
			draft.Embedding.Model = strings.TrimSpace(req.EmbedModel)
		}

	}
	if d := a.desktopSettings; d != nil && d.current.Revision != req.ExpectedRevision {
		// A retried submit may follow a lost response or interrupted prompt seed.
		active := a.cfg.LLMClient
		if !d.current.BeforeSetup && d.current.Revision == req.ExpectedRevision+1 && sameProviderEndpoint(active, draft.LLMClient) &&
			active.ActiveModel() == draft.LLMClient.ActiveModel() && active.ActiveAPIKey() == draft.LLMClient.ActiveAPIKey() {
			return nil
		}
		return errStaleRevision
	}
	next := a.llm
	connection := a.primaryConnection
	if a.httpClient != nil {
		built, health, err := buildPrimary(draft.LLMClient, a.httpClient, a.providerAuth)
		if err != nil {
			return errors.New("could not prepare the selected provider")
		}
		next, connection = built, health
	}
	var summary llm.Provider
	var summaryModel string
	if a.desktopSettings != nil && draft.Summary.Enabled {
		var buildErr error
		summary, summaryModel, buildErr = buildSummaryLLMWithAuth(&draft, a.httpClient, a.providerAuth)
		if buildErr != nil {
			return errSetupInvalid
		}
	}
	trace := signals.Correlation{Operation: signals.OperationSetup}.ChildSpan()
	if a.singleUser {
		a.verifyingSetup.Store(true)
		defer a.verifyingSetup.Store(false)
		if err := a.verifySetup(ctx, trace, draft.LLMClient, req.AllowInference); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return errors.New("Setup cancelled.")
	}
	start := time.Now()
	var err error
	if a.desktopSettings != nil {
		err = a.desktopSettings.commit(req.ExpectedRevision, draft.LLMClient)
	} else {
		err = a.persistSetup(&draft)
	}
	a.recordSetupStep(ctx, trace, signals.StepCommit, start, err)
	if err != nil {
		if errors.Is(err, errStaleRevision) || errors.Is(err, errSetupRestore) || errors.Is(err, errSetupInvalid) {
			return err
		}
		return errors.New("could not save setup. Check storage and credentials before retrying")
	}
	start = time.Now()
	// Publish only the fields owned by onboarding. Other subsystems keep
	// references to the same config object.
	a.cfg.ConfigPath = draft.ConfigPath
	a.cfg.LLMClient = draft.LLMClient
	a.cfg.Summary.LLMClient = draft.Summary.LLMClient
	a.cfg.Embedding = draft.Embedding
	if req.MemoryEnabled != nil {
		a.cfg.Memory.Enabled = draft.Memory.Enabled
		a.cfg.MemoryConfigured = draft.MemoryConfigured
		a.cfg.EvolvingMemory.Enabled = draft.EvolvingMemory.Enabled
		a.cfg.BeliefMemory.Enabled = draft.BeliefMemory.Enabled
		a.cfg.Magma.Enabled = draft.Magma.Enabled
	}
	if a.httpClient != nil {
		a.llm, a.primaryConnection = next, connection
		if a.engine != nil {
			a.engine.LLM = next
			a.engine.Model = resolveLLMClientModel(draft.LLMClient)
		}
	}
	if a.desktopSettings != nil && draft.Summary.Enabled {
		if err := a.refreshSummaryRuntime(summary, summaryModel); err != nil {
			return errSetupSave
		}
	}
	a.recordSetupStep(ctx, trace, signals.StepActivation, start, nil)
	return nil
}

func (a *app) recordSetupStep(ctx context.Context, trace signals.Correlation, step signals.SetupStep, start time.Time, err error) {
	if a.recorder == nil {
		return
	}
	event := signals.SetupStepEnded{Step: step, Duration: time.Since(start), Outcome: signals.OutcomeSuccess}
	if err != nil {
		event.Outcome = signals.OutcomeFailed
		var failure *probeFailure
		switch {
		case errors.As(err, &failure):
			event.Error = failure.code
			if failure.code == signals.ErrProviderTimeout {
				event.Outcome = signals.OutcomeTimeout
			}
			if failure.code == signals.ErrInterrupted {
				event.Outcome = signals.OutcomeCancelled
			}
		case errors.Is(err, errSetupInvalid):
			event.Error = signals.ErrSettingsInvalid
		case errors.Is(err, errSetupRead), errors.Is(err, errSetupSave), errors.Is(err, errSetupRestore):
			event.Error = signals.ErrCredentialStore
		default:
			event.Error = signals.ErrStorageUnavailable
		}
	}
	a.recorder.Record(signals.WithCorrelation(ctx, trace.ChildSpan()), event)
}

func (a *app) hasPrimaryCredential() bool {
	if a == nil || a.cfg == nil || a.cfg.LLMClient.Disconnected {
		return false
	}
	provider := config.NormalizeProvider(a.cfg.LLMClient.Provider)
	if !providerauth.IsOAuthProvider(provider) {
		if a.singleUser && (a.cfg.LLMClient.ActiveModel() == "" || a.cfg.LLMClient.ActiveBaseURL() == "") {
			return false
		}
		return config.HasPrimaryLLMCredentials(a.cfg)
	}
	if a.primaryCredentialStore == nil {
		return false
	}
	credential, found, err := a.primaryCredentialStore.LoadCredential(provider)
	return err == nil && found && credential.Kind == credentials.KindOAuth && credential.Valid()
}

// applyProviderDefaultExtraParams sets the chosen provider's ExtraParams to the
// built-in defaults during onboarding so they appear (and can be edited) in the
// UI. Providers with no defaults (e.g. local) are left untouched.
func applyProviderDefaultExtraParams(cfg *config.Config, provider string) {
	params := config.DefaultProviderExtraParams(provider)
	if len(params) == 0 {
		return
	}
	pd, _ := config.ProviderDefaults(provider)
	switch pd.Backend {
	case "anthropic":
		cfg.LLMClient.Anthropic.ExtraParams = params
	case "google":
		cfg.LLMClient.Google.ExtraParams = params
	default:
		cfg.LLMClient.OpenAI.ExtraParams = params
	}
}

// seedDependentLLMClients gives every optional subsystem a complete, usable
// client configuration during onboarding without enabling that subsystem.
// Memory jobs no longer carry dedicated LLM clients; they bind specialists
// (or fall back to the primary client) at runtime.
func seedDependentLLMClients(cfg *config.Config) {
	if cfg == nil {
		return
	}

	cfg.Summary.LLMClient = cloneSetupLLMClient(cfg.LLMClient)
}

func cloneSetupLLMClient(in config.LLMClientConfig) config.LLMClientConfig {
	out := in
	out.OpenAI.ExtraHeaders = cloneSetupStringMap(in.OpenAI.ExtraHeaders)
	out.OpenAI.ExtraParams = cloneSetupAnyMap(in.OpenAI.ExtraParams)
	out.Anthropic.ExtraParams = cloneSetupAnyMap(in.Anthropic.ExtraParams)
	out.Google.ExtraParams = cloneSetupAnyMap(in.Google.ExtraParams)
	return out
}

func cloneSetupStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneSetupAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = cloneSetupAnyValue(value)
	}
	return out
}

func cloneSetupAnyValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneSetupAnyMap(typed)
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = cloneSetupAnyValue(item)
		}
		return out
	case []string:
		return append([]string(nil), typed...)
	default:
		return value
	}
}

func (a *app) persistSetup(cfg *config.Config) error {
	persistPrimaryAPIKey := a.primaryCredentialStore == nil
	if cfg == nil {
		return fmt.Errorf("nil config")
	}
	path := firstNonEmptyTrimmed(cfg.ConfigPath, findConfigYAMLPath())
	if err := ensureConfigParentDir(path); err != nil {
		return err
	}

	root, err := readSettingsYAML(path)
	if err != nil {
		return err
	}

	setNestedMapValue(root, []string{"llm_client", "provider"}, cfg.LLMClient.Provider)
	persistBackend := "openai"
	if pd, ok := config.ProviderDefaults(cfg.LLMClient.Provider); ok {
		persistBackend = pd.Backend
	}
	if !sameProviderEndpoint(a.cfg.LLMClient, cfg.LLMClient) {
		deleteNestedMapValue(root, []string{"llm_client", persistBackend, "extraHeaders"})
	}
	if !persistPrimaryAPIKey {
		deleteNestedMapValue(root, []string{"llm_client", persistBackend, "apiKey"})
	}
	switch persistBackend {
	case "anthropic":
		if persistPrimaryAPIKey {
			setNestedMapValue(root, []string{"llm_client", "anthropic", "apiKey"}, cfg.LLMClient.Anthropic.APIKey)
		}
		if cfg.LLMClient.Anthropic.Model != "" {
			setNestedMapValue(root, []string{"llm_client", "anthropic", "model"}, cfg.LLMClient.Anthropic.Model)
		}
		if cfg.LLMClient.Anthropic.BaseURL != "" {
			setNestedMapValue(root, []string{"llm_client", "anthropic", "baseURL"}, cfg.LLMClient.Anthropic.BaseURL)
		}
		if len(cfg.LLMClient.Anthropic.ExtraParams) > 0 {
			setNestedMapValue(root, []string{"llm_client", "anthropic", "extraParams"}, cfg.LLMClient.Anthropic.ExtraParams)
		}
	case "google":
		if persistPrimaryAPIKey {
			setNestedMapValue(root, []string{"llm_client", "google", "apiKey"}, cfg.LLMClient.Google.APIKey)
		}
		if cfg.LLMClient.Google.Model != "" {
			setNestedMapValue(root, []string{"llm_client", "google", "model"}, cfg.LLMClient.Google.Model)
		}
		if cfg.LLMClient.Google.BaseURL != "" {
			setNestedMapValue(root, []string{"llm_client", "google", "baseURL"}, cfg.LLMClient.Google.BaseURL)
		}
		if len(cfg.LLMClient.Google.ExtraParams) > 0 {
			setNestedMapValue(root, []string{"llm_client", "google", "extraParams"}, cfg.LLMClient.Google.ExtraParams)
		}
	default:
		if persistPrimaryAPIKey {
			setNestedMapValue(root, []string{"llm_client", "openai", "apiKey"}, cfg.LLMClient.OpenAI.APIKey)
		}
		if cfg.LLMClient.OpenAI.Model != "" {
			setNestedMapValue(root, []string{"llm_client", "openai", "model"}, cfg.LLMClient.OpenAI.Model)
		}
		if cfg.LLMClient.OpenAI.BaseURL != "" {
			setNestedMapValue(root, []string{"llm_client", "openai", "baseURL"}, cfg.LLMClient.OpenAI.BaseURL)
		}
		if cfg.LLMClient.OpenAI.API != "" {
			setNestedMapValue(root, []string{"llm_client", "openai", "api"}, cfg.LLMClient.OpenAI.API)
		}
		if len(cfg.LLMClient.OpenAI.ExtraParams) > 0 {
			setNestedMapValue(root, []string{"llm_client", "openai", "extraParams"}, cfg.LLMClient.OpenAI.ExtraParams)
		}
	}

	summary := cfg.Summary.LLMClient
	if !persistPrimaryAPIKey {
		summary.OpenAI.APIKey = ""
		summary.Google.APIKey = ""
		summary.Anthropic.APIKey = ""
	}
	setNestedMapValue(root, []string{"summary", "llm_client"}, summary)
	setNestedMapValue(root, []string{"memory", "specialists"}, cfg.Memory.Specialists)
	setNestedMapValue(root, []string{"memory", "instructions"}, cfg.Memory.Instructions)

	setNestedMapValue(root, []string{"memory", "enabled"}, cfg.Memory.Enabled)
	// The embedding endpoint is persisted regardless of memory: memory is only
	// one of its consumers, and gating the write silently discarded an endpoint
	// the operator had already configured.
	deleteNestedMapValue(root, []string{"embedding", "apiKey"})
	deleteNestedMapValue(root, []string{"embedding", "apiKeySecret"})
	// When a named secret owns the key, cfg.Embedding.APIKey holds the resolved
	// plaintext; persist only the reference so the secret is never written out.
	if secret := strings.TrimSpace(cfg.Embedding.APIKeySecret); secret != "" {
		setNestedMapValue(root, []string{"embedding", "apiKeySecret"}, secret)
		setNestedMapValue(root, []string{"embedding", "apiKey"}, "")
	} else if cfg.Embedding.APIKey != "" && (persistPrimaryAPIKey || (cfg.Embedding.APIKey != cfg.LLMClient.ActiveAPIKey() && cfg.Embedding.APIKey != a.cfg.LLMClient.ActiveAPIKey())) {
		setNestedMapValue(root, []string{"embedding", "apiKey"}, cfg.Embedding.APIKey)
	}
	if cfg.Embedding.BaseURL != "" {
		setNestedMapValue(root, []string{"embedding", "baseURL"}, cfg.Embedding.BaseURL)
	}
	if cfg.Embedding.Model != "" {
		setNestedMapValue(root, []string{"embedding", "model"}, cfg.Embedding.Model)
	}
	if cfg.Embedding.Path != "" {
		setNestedMapValue(root, []string{"embedding", "path"}, cfg.Embedding.Path)
	}

	b, err := yaml.Marshal(root)
	if err != nil {
		return err
	}
	if err := commitSetup(a.primaryCredentialStore, cfg.LLMClient, func() error { return writeSettingsFile(path, b) }); err != nil {
		return err
	}
	cfg.ConfigPath = path
	return nil
}

// Restore the old credential if publication fails after a successful save.
// This legacy pair of files cannot guarantee rollback across process loss.
func commitSetup(store PrimaryCredentialStore, client config.LLMClientConfig, publish func() error) error {
	provider, key := client.Provider, client.ActiveAPIKey()
	if store == nil || providerauth.IsOAuthProvider(provider) {
		return publish()
	}
	prior, found, err := store.LoadCredential(provider)
	if err != nil {
		return errSetupRead
	}
	if key == "" {
		// Startup looks up keys by provider alone. Keep the old key for
		// rollback without authorizing it for the new endpoint.
		if !found || prior.Kind != credentials.KindAPIKey {
			return publish()
		}
		detached := prior
		detached.Kind = credentials.KindDetachedAPIKey
		err = store.SaveCredential(provider, detached)
	} else {
		err = store.Save(provider, key)
	}
	if err != nil {
		return errSetupSave
	}
	if err := publish(); err != nil {
		var restore error
		if found {
			restore = store.SaveCredential(provider, prior)
		} else {
			restore = store.DeleteCredential(provider)
		}
		if restore != nil {
			return errSetupRestore
		}
		return err
	}
	return nil
}
