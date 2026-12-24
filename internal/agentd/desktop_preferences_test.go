package agentd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/llm"

	"github.com/stretchr/testify/require"
)

type desktopEdit func(body string, code int) string

func preferenceFixture(t *testing.T) (*app, desktopEdit) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	const original = "workdir: .\n"
	require.NoError(t, os.WriteFile("config.yaml", []byte(original), 0600))
	cfg, err := config.Load()
	require.NoError(t, err)
	d, _ := profileFixture(t)
	a := &app{cfg: &cfg, desktopSettings: d, singleUser: true}
	h := desktopauth.Middleware("fixture", a.agentdConfigHandler())
	return a, func(body string, code int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPatch, "/api/config", strings.NewReader(body))
		r.Header.Set(desktopauth.HeaderName, "fixture")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, code, w.Code)
		source, err := os.ReadFile("config.yaml")
		require.NoError(t, err)
		require.Equal(t, original, string(source))
		return w.Body.String()
	}
}

func TestDesktopDecisionRevision(t *testing.T) {
	a, send := preferenceFixture(t)
	const save = `{"settingsRevision":0,"configPatch":{"decisions":{"endpoint":"https://example.invalid/v1/decisions","model":"sample"}}}`
	const reset = `{"settingsRevision":1,"configPatch":{"decisions":{"endpoint":"","model":""}}}`
	for _, body := range []string{
		strings.Replace(save, `"settingsRevision":0,`, "", 1),
		strings.Replace(save, `"settingsRevision":0`, `"settingsRevision":null`, 1),
		strings.Replace(save, `"model"`, `"apiKey"`, 1),
		strings.Replace(save, "example.invalid", "sample@example.invalid", 1),
		strings.Replace(save, "sample", "", 1),
		strings.Replace(save, "sample", "bad\\nmodel", 1),
		strings.Replace(save, `"decisions":`, `"other":{},"decisions":`, 1),
		strings.Replace(save, `"decisions":`, `"Decisions":`, 1),
		`{"settingsRevision":0,"configPatch":{"__root":{"decisions":{}}}}`,
	} {
		send(body, 400)
	}
	a.singleUser = false
	send(save, 403)
	a.singleUser = true
	require.Contains(t, send(save, 200), `"settingsRevision":1`)
	send(save, 200)
	want := config.DecisionsConfig{Endpoint: "https://example.invalid/v1/decisions", Model: "sample"}
	require.Equal(t, want, a.decisionDefaults())
	require.Equal(t, want, a.currentAgentdSettings().ServerConfig.Decisions)
	require.Equal(t, "sample", a.decisionPresets()[0].Model)
	send(strings.Replace(reset, "1", "0", 1), 409)
	d := a.desktopSettings
	fresh := desktopSettings{dir: d.dir, keys: d.keys}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, want, cfg.Decisions)
	send(reset, 200)
	require.Equal(t, config.DecisionsConfig{}, a.decisionDefaults())
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, config.DecisionsConfig{}, cfg.Decisions)

	withSecret := strings.NewReplacer(`"settingsRevision":0`, `"settingsRevision":2`, `"model":"sample"`, `"model":"sample","apiKeySecret":"hosted-key"`).Replace(save)
	send(strings.Replace(withSecret, `"hosted-key"`, "7", 1), 400)
	send(strings.Replace(withSecret, "hosted-key", "bad\\nname", 1), 400)
	send(strings.Replace(withSecret, "apiKeySecret", "apiKey", 1), 400)
	require.Contains(t, send(withSecret, 200), `"apiKeySecret":"hosted-key"`)
	want.APIKeySecret = "hosted-key"
	require.Equal(t, want, a.decisionDefaults())
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, want, cfg.Decisions)
}

func TestDesktopPromptRevision(t *testing.T) {
	a, send := preferenceFixture(t)
	a.cfg.PromptOverrides.MemoryInstructions = "previous"
	const summary = `{"summaryInstructions":"  keep IDs  ","settingsRevision":0}`
	const prompts = `{"promptBaseSystem":"new instructions","promptToolDiscoveryDirective":"test","settingsRevision":1}`
	send(summary, 200)
	send(summary, 200)
	require.Equal(t, "keep IDs", a.currentSummaryInstructions())
	require.Equal(t, "keep IDs", a.currentAgentdSettings().SummaryInstructions)
	send(prompts, 200)
	send(strings.Replace(summary, "keep IDs", "no", 1), 409)
	send(`{"settingsRevision":2,"promptSkillDiscoveryInstructions":"load carefully"}`, 200)
	send(`{"settingsRevision":3,"promptBaseSystem":null}`, 400)
	send(`{"summaryInstructions":"secret"}`, 400)
	send(`{"settingsRevision":3,"promptMemoryInstructions":"sample","configSource":"private"}`, 400)
	send(`{"settingsRevision":3,"promptMemoryInstructions":"bad\u0000text"}`, 400)
	require.Empty(t, a.cfg.PromptOverrides.BaseSystem)
	settings := a.currentAgentdSettings()
	require.Equal(t, "load carefully", settings.PromptSkillDiscoveryInstructions)
	require.Equal(t, "test", settings.PromptToolDiscoveryDirective)
	require.Equal(t, "previous", settings.PromptMemoryInstructions)
	require.Contains(t, settings.PromptBaseSystem, "new instructions")
	d := a.desktopSettings
	fresh := desktopSettings{dir: d.dir, keys: d.keys}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, "keep IDs", cfg.Summary.Instructions)
	require.Equal(t, "previous", cfg.PromptOverrides.MemoryInstructions)
	require.Equal(t, "new instructions", cfg.PromptOverrides.BaseSystem)
	require.Equal(t, "load carefully", cfg.PromptOverrides.SkillDiscoveryInstructions)
	send(`{"settingsRevision":3,"summaryInstructions":"","promptBaseSystem":""}`, 200)
	require.NoError(t, fresh.restore(&cfg))
	require.Empty(t, cfg.PromptOverrides.BaseSystem)
	require.Empty(t, cfg.Summary.Instructions)
	require.Empty(t, a.currentSummaryInstructions())
	root := map[string]any{}
	applyOtherSettingsYAML(root, settings)
	require.NotContains(t, root, "promptOverrides")
	require.NotContains(t, root["summary"], "instructions")
}

func TestDesktopAdvancedRevision(t *testing.T) {
	a, send := preferenceFixture(t)
	t.Cleanup(func() { llm.SetContextWindowOverrides(nil, 0) })
	const sizes = `{"settingsRevision":0,"configPatch":{"models":{"contextWindows":{"local":48000},"defaultContextWindowTokens":72000}}}`
	for _, value := range []string{
		`"models":{"contextWindows":{"bad":-8}}`,
		`"models":{"contextWindows":{" bad":40}}`,
		`"models":{"contextWindows":{"bad":2.1}}`,
		`"models":{"defaultContextWindowTokens":-1}`,
		`"MODELS":{"defaultContextWindowTokens":20}`,
		`"skillState":{"maxPatchBytes":800,"maxStateBytes":200}`,
		`"harness":{"mode":"bogus"}`,
		`"harness":{"mode":"workflow","compact":{"phaseThresholds":[0.7,0.3]}}`,
		`"archaeology":{"autoActivate":{"minConfidence":2}}`,
		`"archaeology":{"retrieval":{"timeoutMs":-2}}`,
		`"models":{"apiKey":"not a setting"}`,
		`"models":null`,
		`"models":{},"harness":{}`,
		`"__root":{"models":{"contextWindows":{"local":10}}}`,
	} {
		send(`{"settingsRevision":0,"configPatch":{`+value+`}}`, 400)
	}
	send(strings.Replace(sizes, `"settingsRevision":0,`, "", 1), 400)
	send(sizes, 200)
	send(sizes, 200)
	require.Equal(t, 48000, llm.ResolveContextWindow("local", 0))
	require.Equal(t, 72000, llm.ResolveContextWindow("unknown-desktop-model", 0))
	send(strings.Replace(sizes, "48000", "51", 1), 409)
	send(`{"settingsRevision":1,"configPatch":{"skillState":{"enabled":true,"maxSteps":17,"strict":true}}}`, 200)
	send(`{"settingsRevision":2,"configPatch":{"harness":{"mode":"workflow","enabled":true,"maxRetriesPerStep":5}}}`, 200)
	send(`{"settingsRevision":3,"configPatch":{"archaeology":{"enabled":true,"decisionDistiller":true,"retrieval":{"maxDecisionsPerPrompt":7}}}}`, 200)
	next := a.currentAgentdSettings().ServerConfig
	require.Equal(t, 17, next.SkillState.MaxSteps)
	require.Equal(t, 5, next.Harness.MaxRetriesPerStep)
	require.True(t, next.Archaeology.Enabled)
	require.Equal(t, 48000, next.Models.ContextWindows["local"])
	require.NotEqual(t, 17, a.cfg.SkillState.MaxSteps)
	d := a.desktopSettings
	fresh := desktopSettings{dir: d.dir, keys: d.keys}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, next.Models, cfg.Models)
	require.Equal(t, next.Harness, cfg.Harness)
	require.Equal(t, next.SkillState, cfg.SkillState)
	require.Equal(t, next.Archaeology, cfg.Archaeology)
	send(`{"settingsRevision":4,"configPatch":{"models":{"contextWindows":{},"defaultContextWindowTokens":0}}}`, 200)
	require.NoError(t, fresh.restore(&cfg))
	require.Empty(t, cfg.Models.ContextWindows)
	require.NotEqual(t, 48000, llm.ResolveContextWindow("local", 0))
}

func TestDesktopVisionSettings(t *testing.T) {
	a, send := preferenceFixture(t)
	for _, bad := range []string{
		`"baseURL":"https://user:pass@host","model":"test"`,
		`"baseURL":"https://host?token=test","model":"test"`,
		`"baseURL":"http://remote.test","model":"test"`,
		`"baseURL":"https://host","model":""`,
		`"apiKeySecret":"key"`,
		`"baseURL":"https://host","model":"test","apiKeySecret":"not a name"`,
		`"apiKey":"key"`,
	} {
		send(`{"settingsRevision":0,"configPatch":{"imageTool":{`+bad+`}}}`, 400)
	}
	const edit = `{"settingsRevision":0,"configPatch":{"imageTool":{"baseURL":"http://127.0.0.1:3030/v1","model":"local","apiKeySecret":"vision.local"}}}`
	send(edit, 200)
	send(strings.Replace(edit, "3030", "3031", 1), 409)
	got := a.currentAgentdSettings().ServerConfig.ImageTool
	require.Equal(t, "vision.local", got.APIKeySecret)
	require.Equal(t, "local", got.Model)
	d := a.desktopSettings
	fresh := desktopSettings{dir: d.dir, keys: d.keys}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, got, cfg.ImageTool)
	send(`{"settingsRevision":1,"configPatch":{"imageTool":{"baseURL":"","model":""}}}`, 200)
	require.NoError(t, fresh.restore(&cfg))
	require.Zero(t, cfg.ImageTool)
}

func TestDesktopToolDefaults(t *testing.T) {
	a, send := preferenceFixture(t)
	for _, patch := range []string{
		`"toolDefaults":{"enableTools":true}`,
		`"toolDefaults":{"enableTools":true,"allowTools":[],"maxDiscoveredTools":20}`,
		`"toolDefaults":{"enableTools":true,"allowTools":["browser","browser"],"maxDiscoveredTools":20}`,
		`"toolDefaults":{"enableTools":false,"allowTools":["browser"],"maxDiscoveredTools":-1}`,
	} {
		send(`{"settingsRevision":0,"configPatch":{`+patch+`}}`, 400)
	}
	send(`{"configPatch":{"arbitrary":{"enabled":true}}}`, 400)
	send(`{"settingsRevision":0,"configPatch":{"toolDefaults":{"enableTools":true,"allowTools":["help"],"maxDiscoveredTools":8}}}`, 200)
	// The Code QA panel was removed; saving it is an unknown edit.
	send(`{"settingsRevision":1,"configPatch":{"codeQA":{"enabled":true}}}`, 400)
	next := a.currentAgentdSettings().ServerConfig
	require.True(t, next.EnableTools)
	require.Equal(t, 8, next.MaxDiscoveredTools)
	require.Equal(t, []string{"help"}, next.ToolAllowList)
	d := a.desktopSettings
	fresh := desktopSettings{dir: d.dir, keys: d.keys}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, next.ToolAllowList, cfg.ToolAllowList)
}

func TestDesktopSummaryBoundary(t *testing.T) {
	a, send := preferenceFixture(t)
	primary := config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{BaseURL: "https://chat.example/v1", Model: "primary", APIKey: "primary-key", ExtraHeaders: map[string]string{"X-Private": "primary-header"}}}
	a.cfg.LLMClient = primary
	seedDependentLLMClients(a.cfg)
	a.namedSecretsStore = newTestSecretsStore(t, "SUMMARY_KEY", "summary-key")
	send(`{"summaryEnabled":true}`, 400)
	for _, edit := range []string{
		`"summaryUrl":"https://user:pw@other.example"`,
		`"summaryUrl":"http://other.example","summaryApiKeySecret":"SUMMARY_KEY"`,
		`"summaryUrl":"https://other.example","summaryApiKeySecret":"missing","summaryEnabled":true`,
		`"summaryPostCompactionPercent":120`,
		`"summaryEnabled":true,"llmApiKey":"private"`,
	} {
		send(`{"settingsRevision":0,`+edit+`}`, 400)
	}
	const edit = `{"settingsRevision":0,"summaryUrl":"https://other.example/v1","summaryModel":"compact","summaryApiKeySecret":"SUMMARY_KEY","summaryEnabled":true,"summaryMinKeepLastMessages":3}`
	send(edit, 200)
	require.Equal(t, "summary-key", a.cfg.Summary.LLMClient.ActiveAPIKey())
	require.Empty(t, a.cfg.Summary.LLMClient.OpenAI.ExtraHeaders)
	require.Equal(t, "primary-key", a.cfg.LLMClient.ActiveAPIKey())
	send(`{"settingsRevision":0,"summaryEnabled":false}`, 409)
	d := a.desktopSettings
	raw, err := os.ReadFile(filepath.Join(d.dir, settingsName))
	require.NoError(t, err)
	for _, needle := range []string{"primary-key", "primary-header", "summary-key"} {
		require.NotContains(t, string(raw), needle)
	}
	fresh := desktopSettings{dir: d.dir, keys: d.keys}
	cfg := config.Config{LLMClient: primary}
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, "https://other.example/v1", cfg.Summary.LLMClient.ActiveBaseURL())
	require.Equal(t, "compact", cfg.Summary.LLMClient.ActiveModel())
	require.Equal(t, "SUMMARY_KEY", cfg.Summary.APIKeySecret)
	require.Empty(t, cfg.Summary.LLMClient.ActiveAPIKey())
	require.Equal(t, 3, cfg.Summary.MinKeepLastMessages)
	send(`{"settingsRevision":1,"summaryUrl":"https://third.example/v1"}`, 400)
	send(`{"settingsRevision":1,"summaryUrl":"https://chat.example/v1","summaryModel":"primary","summaryApiKeySecret":""}`, 200)
	require.Equal(t, "primary-key", a.cfg.Summary.LLMClient.ActiveAPIKey())
	cfg.LLMClient.SetActiveModel("new-primary")
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, "new-primary", cfg.Summary.LLMClient.ActiveModel())

	// Private LAN HTTP with llamacpp + named secret is allowed and persists across restore.
	send(`{"settingsRevision":2,"summaryProvider":"llamacpp","summaryUrl":"http://192.168.1.7:32182/v1","summaryModel":"Mistral-5-Nano","summaryApiKeySecret":"SUMMARY_KEY","summaryEnabled":true,"summaryContextWindowTokens":230000,"summaryMaxSummaryChunkTokens":8192}`, 200)
	require.Equal(t, "llamacpp", a.cfg.Summary.LLMClient.Provider)
	require.Equal(t, "http://192.168.1.7:32182/v1", a.cfg.Summary.LLMClient.ActiveBaseURL())
	require.Equal(t, "summary-key", a.cfg.Summary.LLMClient.ActiveAPIKey())
	require.Equal(t, 230000, a.cfg.Summary.ContextWindowTokens)
	require.Equal(t, 8192, a.cfg.Summary.MaxSummaryChunkTokens)
	restored := config.Config{LLMClient: primary}
	require.NoError(t, fresh.restore(&restored))
	require.Equal(t, "llamacpp", restored.Summary.LLMClient.Provider)
	require.Equal(t, "http://192.168.1.7:32182/v1", restored.Summary.LLMClient.ActiveBaseURL())
	require.Equal(t, "SUMMARY_KEY", restored.Summary.APIKeySecret)

	// Existing saved key-provider summary with empty secret (inheriting primary) stays valid on restore.
	require.True(t, (summaryPreferences{
		Provider: "openrouter",
		Model:    "deepseek/deepseek-chat",
		URL:      "https://openrouter.ai/api/v1",
		Secret:   "",
		Enabled:  true,
	}).valid())
}

func TestRejectUnreadablePreferenceBeforePublication(t *testing.T) {
	a, _ := preferenceFixture(t)
	d := a.desktopSettings
	require.ErrorIs(t, d.commitPreferences(0, func(next *settingsDocument) { next.LogLevel = "not-valid" }), errSetupInvalid)
	require.NoFileExists(t, filepath.Join(d.dir, settingsName))
	require.NoFileExists(t, filepath.Join(d.dir, pendingSettingsName))
	require.Zero(t, d.current.Revision)
}

func TestDesktopRuntimeEdits(t *testing.T) {
	a, send := preferenceFixture(t)
	for _, field := range []string{
		`"agentRunTimeoutSeconds":-1`, `"toolOutputTokenLimit":-2`, `"sandboxReadPaths":["../escape"]`, `"sandboxNetworkAllowedDomains":[""]`,
		`"lexMinifyLevel":7`, `"blockBinaries":"path/to/bin"`, `"webSearxngUrl":"http://unused"`,
		`"rerankApiKey":"private"`, `"rerankApiHeaders":{"X-Auth":"private"}`, `"rerankEnabled":true,"rerankBaseUrl":"http://remote.example","rerankModel":"model"`,
		`"agentRunTimeoutSeconds":null`, `"sandboxNetworkEnabled":true,"unknown":false`,
	} {
		send(`{"settingsRevision":0,`+field+`}`, 400)
	}
	send(`{"settingsRevision":0,"sandboxNetworkEnabled":false,"blockBinaries":"blocked","sandboxNetworkAllowedDomains":["example.org"],"agentRunTimeoutSeconds":32,"maxCommandSeconds":3,"toolOutputTokenLimit":-1}`, 200)
	send(`{"settingsRevision":1,"lexMinifyEnabled":true,"lexMinifyLevel":2}`, 200)
	send(`{"settingsRevision":1,"sandboxNetworkEnabled":true}`, 409)
	send(`{"settingsRevision":2,"sandboxNetworkAllowedDomains":[],"agentRunTimeoutSeconds":0}`, 200)
	next := a.currentAgentdSettings()
	require.False(t, *next.SandboxNetworkEnabled)
	require.Equal(t, 3, next.MaxCommandSeconds)
	require.Equal(t, 0, next.AgentRunTimeoutSeconds)
	require.Equal(t, -1, next.ToolOutputTokenLimit)
	require.True(t, next.LexMinifyEnabled)
	require.Empty(t, next.SandboxNetworkAllowedDomains)
	require.NotEqual(t, 3, a.cfg.Exec.MaxCommandSeconds)
	d := a.desktopSettings
	fresh := desktopSettings{dir: d.dir, keys: d.keys}
	cfg := config.Config{AgentRunTimeoutSeconds: 5}
	cfg.Exec.Sandbox.Network.AllowedDomains = []string{"old"}
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, 3, cfg.Exec.MaxCommandSeconds)
	require.Equal(t, 0, cfg.AgentRunTimeoutSeconds)
	require.Equal(t, []string{"blocked"}, cfg.Exec.BlockBinaries)
	require.Empty(t, cfg.Exec.Sandbox.Network.AllowedDomains)
	require.True(t, cfg.LexMinify.Enabled)
}

func TestDesktopReranking(t *testing.T) {
	a, send := preferenceFixture(t)
	a.namedSecretsStore = newTestSecretsStore(t, "rank", "private")
	a.cfg.Reranking.APIKey = "old-private"
	a.cfg.Reranking.Headers = map[string]string{"Private": "secret"}
	send(`{"settingsRevision":0,"rerankEnabled":true,"rerankApiKeySecret":"rank","rerankBaseUrl":"https://example.org","rerankModel":"rank-model","rerankPath":"/v1/rerank","rerankApiHeader":"Authorization"}`, 200)
	next := a.currentAgentdSettings()
	require.Equal(t, "https://example.org", next.RerankBaseURL)
	require.Empty(t, next.RerankAPIKey)
	require.Empty(t, next.RerankAPIHeaders)
	send(`{"settingsRevision":1,"rerankBaseUrl":"https://other.example"}`, 400)
	d := a.desktopSettings
	raw, err := os.ReadFile(filepath.Join(d.dir, settingsName))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private")
	fresh := desktopSettings{dir: d.dir, keys: d.keys}
	var cfg config.Config
	require.NoError(t, fresh.restore(&cfg))
	require.Equal(t, "rank-model", cfg.Reranking.Model)
	require.Empty(t, cfg.Reranking.APIKey)
}
