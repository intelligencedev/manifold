package agentd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/magma"
	"manifold/internal/config"
	"manifold/internal/constitution"
	"manifold/internal/durable"
	"manifold/internal/embedding"
	"manifold/internal/fleet"
	"manifold/internal/httpapi"
	llmpkg "manifold/internal/llm"
	"manifold/internal/observability"
	"manifold/internal/persistence/databases"
	"manifold/internal/playground"
	"manifold/internal/playground/artifacts"
	"manifold/internal/playground/dataset"
	"manifold/internal/playground/eval"
	"manifold/internal/playground/experiment"
	"manifold/internal/playground/provider"
	playgroundregistry "manifold/internal/playground/registry"
	"manifold/internal/playground/worker"
	"manifold/internal/profile"
	"manifold/internal/projects"
	"manifold/internal/providerauth"
	ragreranker "manifold/internal/rag/reranker"
	"manifold/internal/specialists"
	"manifold/internal/tools"
	agenttools "manifold/internal/tools/agents"
	tooldiscovery "manifold/internal/tools/discovery"
	"manifold/internal/trust"
	"manifold/internal/workspaces"
)

type appStartupDeps struct {
	connection      *primaryConnection
	httpClient      *http.Client
	llm             llmpkg.Provider
	summaryLLM      llmpkg.Provider
	summaryModel    string
	mgr             databases.Manager
	durableClient   *durable.Client
	durableRegistry *durable.Registry
	tooling         appTooling
	routing         appRouting
}

func buildAppStartup(ctx context.Context, cfg *config.Config, providerAuth *providerauth.Manager, accessToken string) (appStartupDeps, error) {
	httpClient := observability.NewHTTPClient(nil)
	llmpkg.ConfigureLocalBuffers(cfg.Obs.Local.MaxTraces, cfg.Obs.Local.MaxSpansPerTrace)
	llm, connection, err := buildPrimary(cfg.LLMClient, httpClient, providerAuth)
	if err != nil {
		return appStartupDeps{}, fmt.Errorf("build llm provider: %w", err)
	}
	mgr, err := databases.NewManager(ctx, cfg.Databases)
	if err != nil {
		return appStartupDeps{}, fmt.Errorf("init databases: %w", err)
	}
	deps, err := buildDatabaseDeps(ctx, cfg, httpClient, llm, mgr, providerAuth, accessToken)
	if err != nil {
		mgr.Close()
		return appStartupDeps{}, err
	}
	deps.connection = connection
	return deps, nil
}

// buildDatabaseDeps builds the parts that need an open database. Its caller
// closes mgr when it fails.
func buildDatabaseDeps(ctx context.Context, cfg *config.Config, httpClient *http.Client, llm llmpkg.Provider, mgr databases.Manager, providerAuth *providerauth.Manager, accessToken string) (appStartupDeps, error) {
	if err := initializeCommandPolicy(ctx, cfg, mgr.CommandPolicy); err != nil {
		return appStartupDeps{}, fmt.Errorf("init command policy: %w", err)
	}
	// Must precede initAppTooling: the embedder and RAG service capture the
	// embedding credential when they are constructed.
	resolveEmbeddingAPIKey(ctx, mgr.NamedSecrets, cfg)
	if cfg.Reranking.Enabled && cfg.Reranking.APIKeySecret != "" {
		cfg.Reranking.APIKey = ""
		if mgr.NamedSecrets != nil {
			value, ok, err := mgr.NamedSecrets.GetValue(ctx, systemUserID, cfg.Reranking.APIKeySecret)
			if err == nil && ok {
				cfg.Reranking.APIKey = strings.TrimSpace(value)
			}
		}
		if cfg.Reranking.APIKey == "" {
			cfg.Reranking.Enabled = false
			log.Warn().Msg("reranking_secret_unresolved")
		}
	}
	resolveZeroMemAPIKey(ctx, mgr.NamedSecrets, cfg)
	// The summary client captures its key when built, so resolve its secret
	// (which needs the database) first.
	if profile.DesktopActive() && cfg.Summary.APIKeySecret != "" {
		cfg.Summary.LLMClient.SetActiveAPIKey("")
	}
	resolveSummaryAPIKey(ctx, mgr.NamedSecrets, cfg)
	if profile.DesktopActive() && cfg.Summary.APIKeySecret != "" && cfg.Summary.LLMClient.ActiveAPIKey() == "" {
		// A missing optional credential must not prevent the user opening Settings to repair it.
		cfg.Summary.Enabled, cfg.SummaryEnabled = false, false
	}
	summaryLLM, summaryModel, err := buildSummaryLLMWithAuth(cfg, httpClient, providerAuth)
	if err != nil {
		return appStartupDeps{}, fmt.Errorf("build summary llm provider: %w", err)
	}
	durableClient := durable.NewClient(mgr.Durable)
	durableRegistry := durable.NewRegistry()
	tooling, err := initAppTooling(ctx, cfg, httpClient, llm, mgr)
	if err != nil {
		return appStartupDeps{}, err
	}
	routing := initAppRouting(ctx, cfg, httpClient, accessToken, mgr, tooling)
	return appStartupDeps{
		httpClient:      httpClient,
		llm:             llm,
		summaryLLM:      summaryLLM,
		summaryModel:    summaryModel,
		mgr:             mgr,
		durableClient:   durableClient,
		durableRegistry: durableRegistry,
		tooling:         tooling,
		routing:         routing,
	}, nil
}

func (deps appStartupDeps) shellDeps(cfg *config.Config) appShellDeps {
	return appShellDeps{
		cfg:              cfg,
		httpClient:       deps.httpClient,
		mgr:              deps.mgr,
		llm:              deps.llm,
		summaryLLM:       deps.summaryLLM,
		durableClient:    deps.durableClient,
		durableRegistry:  deps.durableRegistry,
		tooling:          deps.tooling,
		routing:          deps.routing,
		baseToolRegistry: deps.tooling.baseRegistry,
		toolRegistry:     deps.routing.toolRegistry,
		toolIndex:        deps.routing.toolIndex,
		specReg:          deps.routing.specRegistry,
	}
}

func (deps appStartupDeps) agentRuntimeDeps(ctx context.Context, cfg *config.Config) agentRuntimeDeps {
	return agentRuntimeDeps{
		ctx:          ctx,
		cfg:          cfg,
		llm:          deps.llm,
		summaryLLM:   deps.summaryLLM,
		summaryModel: deps.summaryModel,
		httpClient:   deps.httpClient,
		toolRegistry: deps.routing.toolRegistry,
		specReg:      deps.routing.specRegistry,
		wsMgr:        deps.routing.workspaceManager,
		mgr:          deps.mgr,
	}
}

type appShellDeps struct {
	cfg              *config.Config
	httpClient       *http.Client
	mgr              databases.Manager
	llm              llmpkg.Provider
	summaryLLM       llmpkg.Provider
	durableClient    *durable.Client
	durableRegistry  *durable.Registry
	tooling          appTooling
	routing          appRouting
	baseToolRegistry tools.Registry
	toolRegistry     tools.Registry
	toolIndex        *tooldiscovery.ToolIndex
	specReg          *specialists.Registry
}

func newAppShell(deps appShellDeps) *app {
	a := &app{
		cfg:                deps.cfg,
		httpClient:         deps.httpClient,
		mgr:                &deps.mgr,
		llm:                deps.llm,
		summaryLLM:         deps.summaryLLM,
		durableStore:       deps.mgr.Durable,
		durableClient:      deps.durableClient,
		durableRegistry:    deps.durableRegistry,
		baseToolRegistry:   deps.baseToolRegistry,
		toolRegistry:       deps.toolRegistry,
		toolIndex:          deps.toolIndex,
		specRegistry:       deps.specReg,
		userSpecRegs:       map[int64]*specialists.Registry{systemUserID: deps.specReg},
		runs:               newRunStore(),
		inputRequests:      newInputRequestBroker(),
		warpp:              newWarppService(deps.mgr.Warpp, deps.durableClient),
		codeQARuntime:      newCodeQARuntime(),
		codeQAService:      deps.tooling.codeQAService,
		massRuntime:        newMassRuntime(),
		cliExecutor:        deps.tooling.cliExecutor,
		chromeBrowser:      deps.tooling.chromeBrowser,
		browserChat:        deps.tooling.browserChat,
		safariSessions:     deps.tooling.safariSessions,
		terminalManager:    deps.tooling.terminalManager,
		evolvingSessionTTL: defaultEvolvingSessionTTL,
		mcpStore:           deps.mgr.MCP,
		namedSecretsStore:  deps.mgr.NamedSecrets,
		userPrefsStore:     deps.mgr.UserPreferences,
		commandPolicyStore: deps.mgr.CommandPolicy,
		mcpManager:         deps.routing.mcpManager,
		mcpPool:            deps.routing.mcpPool,
		workspaceManager:   deps.routing.workspaceManager,
		agentCallTool:      deps.routing.agentCallTool,
		transitService:     deps.tooling.transitService,
		ragService:         deps.tooling.ragService,
		fleetBus:           fleet.NewBus(512),
	}
	// Discovery is indexed before the shell exists. Bind the run factory
	// exactly once, before admitting any work.
	if local := deps.routing.local; local != nil {
		local.engine = a.cloneEngine
	}
	if a.mcpPool != nil {
		a.mcpPool.SetToolsChangedCallback(a.refreshToolDiscoveryIndex)
	}
	a.registerDurableHandlers()
	a.durableWorker = durable.NewWorker(deps.mgr.Durable, deps.durableClient, deps.durableRegistry, durable.WorkerOptions{
		PriorTiming:  a.priorChatTiming,
		OnTransition: a.observeDurableChat,
		WorkerID:     fmt.Sprintf("agentd-%d", os.Getpid()),
		Lease:        5 * time.Minute,
		PollInterval: 500 * time.Millisecond,
		QueueConcurrency: map[string]int{
			durableChatQueue:  durableChatWorkerConcurrency,
			durablePulseQueue: 1,
		},
	})
	return a
}

func (a *app) initPersistentServices(ctx context.Context) error {
	trustStore := trust.NewStore(nil)
	a.trustService = trust.NewService(trustStore)
	if err := a.trustService.Init(ctx); err != nil {
		return fmt.Errorf("init trust service: %w", err)
	}
	constitutionStore := constitution.NewStore(nil)
	a.constitutionSvc = constitution.NewService(constitutionStore)
	if err := a.constitutionSvc.Init(ctx); err != nil {
		return fmt.Errorf("init constitution service: %w", err)
	}
	return nil
}

func (a *app) initEvolvingSessionJanitor(ctx context.Context, cfg *config.Config) {
	janitorInterval := defaultEvolvingJanitorInterval
	if cfg.EvolvingMemory.SessionTTLMinutes > 0 {
		a.evolvingSessionTTL = time.Duration(cfg.EvolvingMemory.SessionTTLMinutes) * time.Minute
	}
	if cfg.EvolvingMemory.JanitorIntervalMinutes > 0 {
		janitorInterval = time.Duration(cfg.EvolvingMemory.JanitorIntervalMinutes) * time.Minute
	}
	a.startEvolvingSessionJanitor(ctx, janitorInterval)
}

type agentRuntimeDeps struct {
	ctx          context.Context
	cfg          *config.Config
	llm          llmpkg.Provider
	summaryLLM   llmpkg.Provider
	summaryModel string
	httpClient   *http.Client
	toolRegistry tools.Registry
	specReg      *specialists.Registry
	wsMgr        workspaces.WorkspaceManager
	mgr          databases.Manager
}

func (a *app) initAgentRuntime(deps agentRuntimeDeps) error {
	a.initEngine(deps.cfg, deps.llm, deps.toolRegistry)
	if err := a.initBeliefMemory(deps.cfg, deps.llm, deps.httpClient); err != nil {
		return err
	}
	a.initDelegator(deps.cfg, deps.toolRegistry, deps.specReg, deps.wsMgr)
	return a.initEvolvingMemory(evolvingMemoryDeps{
		cfg:          deps.cfg,
		llm:          deps.llm,
		summaryLLM:   deps.summaryLLM,
		summaryModel: deps.summaryModel,
		httpClient:   deps.httpClient,
		mgr:          deps.mgr,
	})
}

func (a *app) initEngine(cfg *config.Config, llm llmpkg.Provider, toolRegistry tools.Registry) {
	model := resolveLLMClientModel(cfg.LLMClient)
	ctxSize := llmpkg.ResolveContextWindow(model, firstPositiveInt(cfg.Summary.ContextWindowTokens, cfg.SummaryContextWindowTokens))
	a.engine = &agent.Engine{
		LLM:                          llm,
		Tools:                        toolRegistry,
		MaxSteps:                     cfg.MaxSteps,
		MaxToolParallelism:           cfg.MaxToolParallelism,
		ToolOutputTokenLimit:         cfg.ToolOutputTokenLimit,
		System:                       a.composeSystemPrompt(),
		Model:                        model,
		ContextWindowTokens:          ctxSize,
		LexMinifyLevel:               cfg.LexMinify.EffectiveLevel(),
		LexMinifyZones:               cfg.LexMinify.Zones,
		LexMinifyCurrentMax:          cfg.LexMinify.CurrentRequestMaxLevel,
		SummaryInstructions:          a.currentSummaryInstructions,
		SummaryEnabled:               cfg.SummaryEnabled,
		SummaryReserveBufferTokens:   cfg.SummaryReserveBufferTokens,
		SummaryMinKeepLastMessages:   cfg.SummaryMinKeepLastMessages,
		SummaryMaxSummaryChunkTokens: cfg.SummaryMaxSummaryChunkTokens,
		SummaryInputTokenCeiling:     cfg.Summary.InputTokenCeiling,
		SummaryPostCompactionPercent: cfg.Summary.PostCompactionPercent,
		SummaryCallTimeout:           summaryCallTimeout(cfg),
		HarnessEnabled:               cfg.Harness.Enabled,
		HarnessConfig:                harnessRunConfig(cfg.Harness),
		SkillStateConfig:             skillStateRunConfig(cfg.SkillState),
	}
	a.engine.AttachTokenizer(llm, nil)
}

// rebindMagmaMemorySpecialist applies specialist assignment to the already-built
// MAGMA service (created during tooling bootstrap before specialists load).
func (a *app) rebindMagmaMemorySpecialist(cfg *config.Config, mainLLM llmpkg.Provider, httpClient *http.Client) {
	if a == nil || cfg == nil || !cfg.Magma.Enabled || a.ragService == nil {
		return
	}
	ms := a.ragService.MagmaService()
	if ms == nil {
		return
	}
	job, err := resolveMagmaMemoryLLM(cfg, mainLLM, httpClient, a.specRegistry)
	if err != nil {
		log.Warn().Err(err).Msg("magma_memory_specialist_rebind_failed")
		return
	}
	provider := job.Provider
	if provider == nil {
		provider = mainLLM
	}
	prompts := magma.PromptConfig{
		ConsolidationExtraction: job.SystemPrompt,
		IntentClassification:    strings.TrimSpace(cfg.Memory.Instructions.MagmaIntentClassification),
	}
	// Fall back to config-level magma prompts when instructions are empty.
	if prompts.ConsolidationExtraction == "" {
		prompts.ConsolidationExtraction = cfg.Magma.Consolidation.Prompts.ConsolidationExtraction
	}
	if prompts.IntentClassification == "" {
		prompts.IntentClassification = cfg.Magma.Consolidation.Prompts.IntentClassification
	}
	ms.ConfigureLLM(provider, job.Model, prompts)
	log.Info().
		Str("provider", job.ProviderName).
		Str("model", job.Model).
		Str("specialist", job.Specialist).
		Bool("system_override", strings.TrimSpace(job.SystemPrompt) != "").
		Msg("magma_memory_specialist_rebound")
}

func (a *app) initBeliefMemory(cfg *config.Config, llm llmpkg.Provider, httpClient *http.Client) error {
	if !cfg.BeliefMemory.Enabled || !cfg.BeliefMemory.EnableDistillation || cfg.BeliefMemory.Distillation.Mode != "llm" {
		return nil
	}
	job, err := resolveBeliefMemoryLLM(cfg, llm, httpClient, a.specRegistry)
	if err != nil {
		return fmt.Errorf("build belief memory llm provider: %w", err)
	}
	a.beliefLLM = job.Provider
	a.beliefModel = job.Model
	a.beliefSystemPrompt = job.SystemPrompt
	log.Info().
		Bool("enabled", true).
		Str("provider", job.ProviderName).
		Str("model", job.Model).
		Str("specialist", job.Specialist).
		Bool("system_override", strings.TrimSpace(job.SystemPrompt) != "").
		Msg("belief_memory_llm_initialized")
	return nil
}

func (a *app) initDelegator(cfg *config.Config, toolRegistry tools.Registry, specReg *specialists.Registry, wsMgr workspaces.WorkspaceManager) {
	delegator := agenttools.NewDelegator(toolRegistry, specReg, wsMgr, cfg.MaxSteps)
	delegator.SetDefaultTimeout(cfg.AgentRunTimeoutSeconds)
	level, zones, currentMax := cfg.LexMinify.EngineSettings()
	delegator.SetLexMinify(level, zones, currentMax)
	delegator.SetToolOutputTokenLimit(cfg.ToolOutputTokenLimit)
	delegator.SetTeamDelegator(a)
	a.engine.Delegator = delegator
	a.engine.TeamDelegator = a
}

type evolvingMemoryDeps struct {
	cfg          *config.Config
	llm          llmpkg.Provider
	summaryLLM   llmpkg.Provider
	summaryModel string
	httpClient   *http.Client
	mgr          databases.Manager
}

func (a *app) initEvolvingMemory(deps evolvingMemoryDeps) error {
	cfg := deps.cfg
	if !cfg.EvolvingMemory.Enabled {
		return nil
	}
	job, err := resolveEvolvingMemoryLLM(cfg, deps.llm, deps.summaryLLM, deps.summaryModel, deps.httpClient, a.specRegistry)
	if err != nil {
		return fmt.Errorf("build evolving memory llm provider: %w", err)
	}
	memLLM, memModel, memProvider := job.Provider, job.Model, job.ProviderName
	a.evolvingSystemPrompt = job.SystemPrompt
	evStore := memory.EvolvingMemoryStore(nil)
	if deps.mgr.EvolvingMemory != nil {
		evStore = deps.mgr.EvolvingMemory
	}
	magmaSink := a.evolvingMagmaSink(cfg)
	storeJanitorInterval := time.Duration(cfg.EvolvingMemory.StoreJanitorIntervalMinutes) * time.Minute
	a.evolvingCfg = a.evolvingMemoryConfig(cfg, memLLM, memModel, evStore, magmaSink, storeJanitorInterval)
	a.rememMaxInnerSteps = cfg.EvolvingMemory.MaxInnerSteps
	a.engine.EvolvingMemory = memory.NewEvolvingMemory(a.evolvingCfg)
	a.logEvolvingMemoryInitialized(cfg, memProvider, memModel)
	log.Info().
		Str("specialist", job.Specialist).
		Bool("system_override", strings.TrimSpace(job.SystemPrompt) != "").
		Msg("evolving_memory_specialist_bound")
	a.initReMemController(cfg, memLLM, memModel, job.SystemPrompt)
	return nil
}

func (a *app) evolvingMagmaSink(cfg *config.Config) memory.EvolvingMemoryMagmaSink {
	if cfg.Magma.Enabled && a.ragService != nil && a.ragService.MagmaService() != nil {
		return evolvingMagmaSink{service: a.ragService.MagmaService(), workerCount: cfg.Magma.Consolidation.WorkerCount}
	}
	return nil
}

func (a *app) evolvingMemoryConfig(cfg *config.Config, memLLM llmpkg.Provider, memModel string, evStore memory.EvolvingMemoryStore, magmaSink memory.EvolvingMemoryMagmaSink, storeJanitorInterval time.Duration) memory.EvolvingMemoryConfig {
	persistDebounce := defaultEvolvingPersistDebounce
	if cfg.EvolvingMemory.PersistDebounceMs > 0 {
		persistDebounce = time.Duration(cfg.EvolvingMemory.PersistDebounceMs) * time.Millisecond
	}
	var reranker memory.EvolvingMemoryReranker
	if cfg.Reranking.Enabled {
		reranker = evolvingMemoryRAGReranker{reranker: ragreranker.NewClient(cfg.Reranking)}
	}
	return memory.EvolvingMemoryConfig{
		EmbeddingConfig:              cfg.Embedding,
		LLM:                          memLLM,
		Model:                        memModel,
		PersistDebounce:              persistDebounce,
		MaxSize:                      cfg.EvolvingMemory.MaxSize,
		TopK:                         cfg.EvolvingMemory.TopK,
		WindowSize:                   cfg.EvolvingMemory.WindowSize,
		EnableRAG:                    cfg.EvolvingMemory.EnableRAG,
		RetrievalSimilarityThreshold: cfg.EvolvingMemory.RetrievalSimilarityThreshold,
		MinRerankScore:               cfg.EvolvingMemory.MinRerankScore,
		EnableSmartPrune:             cfg.EvolvingMemory.EnableSmartPrune,
		PruneThreshold:               cfg.EvolvingMemory.PruneThreshold,
		RelevanceDecay:               cfg.EvolvingMemory.RelevanceDecay,
		MinRelevance:                 cfg.EvolvingMemory.MinRelevance,
		Reranker:                     reranker,
		PruneQualityFloor:            cfg.EvolvingMemory.PruneQualityFloor,
		ProjectReuseSetting: func() bool {
			if v := a.projectReuseOverride.Load(); v != nil {
				return *v
			}
			return cfg.EvolvingMemory.ProjectReuse
		},
		PromotionAccessThreshold: cfg.EvolvingMemory.PromotionAccessThreshold,
		JanitorInterval:          storeJanitorInterval,
		Metrics:                  memory.NewMemoryMetrics(),
		Store:                    evStore,
		UserID:                   systemUserID,
		MagmaSink:                magmaSink,
	}
}

func (a *app) logEvolvingMemoryInitialized(cfg *config.Config, memProvider, memModel string) {
	log.Info().
		Bool("enabled", true).
		Str("provider", memProvider).
		Str("model", memModel).
		Dur("persistDebounce", a.evolvingCfg.PersistDebounce).
		Dur("sessionTTL", a.evolvingSessionTTL).
		Dur("janitorInterval", time.Duration(cfg.EvolvingMemory.JanitorIntervalMinutes)*time.Minute).
		Int("maxSize", cfg.EvolvingMemory.MaxSize).
		Int("topK", cfg.EvolvingMemory.TopK).
		Float64("retrievalSimilarityThreshold", cfg.EvolvingMemory.RetrievalSimilarityThreshold).
		Float64("minRerankScore", cfg.EvolvingMemory.MinRerankScore).
		Bool("rag", cfg.EvolvingMemory.EnableRAG).
		Bool("rerank", cfg.Reranking.Enabled).
		Bool("smartPrune", cfg.EvolvingMemory.EnableSmartPrune).
		Msg("evolving_memory_initialized")

	mode := strings.ToLower(strings.TrimSpace(cfg.Embedding.Instructions.Mode))
	if mode == "" {
		mode = "auto"
	}
	if mode == "auto" && !embedding.AutoInstructionMatches(cfg.Embedding.Model) {
		log.Warn().
			Str("model", cfg.Embedding.Model).
			Str("mode", mode).
			Msg("embedding_instructions_auto_not_matched; query instructions disabled. set embedding.instructions.mode=enabled if the model expects instruction-prefixed queries")
	}
}

func (a *app) initReMemController(cfg *config.Config, memLLM llmpkg.Provider, memModel, systemPrompt string) {
	if !cfg.EvolvingMemory.ReMemEnabled {
		return
	}
	a.engine.ReMemEnabled = true
	a.engine.ReMemController = memory.NewReMemController(memory.ReMemConfig{
		LLM:           memLLM,
		Model:         memModel,
		Memory:        a.engine.EvolvingMemory,
		MaxInnerSteps: cfg.EvolvingMemory.MaxInnerSteps,
		SystemPrompt:  systemPrompt,
	})
	log.Info().Bool("remem_enabled", true).Int("maxInnerSteps", cfg.EvolvingMemory.MaxInnerSteps).Msg("remem_controller_initialized")
}

func (a *app) initChatMemory(cfg *config.Config, mgr databases.Manager, summaryLLM llmpkg.Provider, summaryModel string) error {
	a.chatStore = mgr.Chat
	if a.chatStore == nil {
		return fmt.Errorf("chat store not initialized")
	}
	a.activityStore = mgr.SpecialistActivity
	if a.activityStore == nil {
		return fmt.Errorf("specialist activity store not initialized")
	}
	a.llmRequestStore = mgr.LLMRequests
	if a.llmRequestStore == nil {
		return fmt.Errorf("llm request store not initialized")
	}
	a.zeroMemSvc = a.newZeroMemService(a.chatStore, cfg.Embedding, cfg.Auth.Enabled, cfg.Memory.ZeroMem)
	if a.zeroMemSvc != nil {
		a.zeroMemSvc.setTransitStore(mgr.Transit)
		if dir, err := config.DefaultConfigDir(); err == nil {
			a.zeroMemSvc.setSnapshotDir(filepath.Join(dir, "zeromem"))
		}
	}

	a.chatMemory = memory.NewManager(a.chatStore, summaryLLM, memory.Config{
		SummaryInstructions:          a.currentSummaryInstructions,
		Enabled:                      cfg.Summary.Enabled,
		CallTimeoutSeconds:           cfg.Summary.CallTimeoutSeconds,
		ReserveBufferTokens:          cfg.Summary.ReserveBufferTokens,
		MinKeepLastMessages:          cfg.Summary.MinKeepLastMessages,
		MaxKeepLastMessages:          cfg.Summary.MaxKeepLastMessages,
		MaxSummaryChunkTokens:        cfg.Summary.MaxSummaryChunkTokens,
		PlainTextContextWindowTokens: cfg.Summary.PlainTextContextWindowTokens,
		ContextWindowTokens:          cfg.Summary.ContextWindowTokens,
		SummaryModel:                 summaryModel,
	})
	return nil
}

func (a *app) initPlaygroundServices(cfg *config.Config, mgr databases.Manager, llm llmpkg.Provider) error {
	if mgr.Playground == nil {
		return fmt.Errorf("playground store not initialized; set databases.defaultDSN or chat DSN")
	}
	artifactDir := filepath.Join(cfg.Workdir, "playground-artifacts")
	artifactStore := artifacts.NewFilesystemStore(artifactDir)
	playgroundRegistry := playgroundregistry.New(mgr.Playground)
	playgroundDataset := dataset.NewService(mgr.Playground)

	playgroundPlanner := experiment.NewPlanner(experiment.PlannerConfig{MaxRowsPerShard: 32, MaxVariantsPerShard: 4})
	playgroundProvider := provider.NewLLMAdapter(llm, cfg.LLMClient.OpenAI.Model)
	playgroundRunner := newPlaygroundSpecialistRunner(a, worker.NewProviderRunner(playgroundProvider))
	playgroundWorker := worker.NewWorkerWithRunner(playgroundRunner, artifactStore)
	playgroundEvals := eval.NewRunner(eval.NewRegistry(), playgroundProvider)
	playgroundService := playground.NewService(playground.Config{MaxConcurrentShards: 4, SpecialistValidator: playgroundRunner}, playground.Dependencies{
		Registry: playgroundRegistry,
		Datasets: playgroundDataset,

		Planner: playgroundPlanner,
		Workers: playgroundWorker,
		Evals:   playgroundEvals,
		Store:   mgr.Playground,
	})
	a.playgroundHandler = httpapi.NewServer(playgroundService)
	a.playgroundService = playgroundService
	return nil
}

func (a *app) initProjectServices(cfg *config.Config) {
	defaultSkillsDir := ""
	if cwd, err := os.Getwd(); err != nil {
		log.Warn().Err(err).Msg("unable_to_resolve_cwd_for_default_skills")
	} else {
		skillsPath := filepath.Join(cwd, "skills")
		if fi, err := os.Stat(skillsPath); err == nil && fi.IsDir() {
			defaultSkillsDir = skillsPath
			log.Info().Str("skillsPath", defaultSkillsDir).Msg("default_skills_source_enabled")
		} else if err == nil {
			log.Warn().Str("skillsPath", skillsPath).Msg("default_skills_source_not_directory")
		} else if !errors.Is(err, os.ErrNotExist) {
			log.Warn().Err(err).Str("skillsPath", skillsPath).Msg("default_skills_source_check_failed")
		}
	}

	a.projectsService = projects.NewService(cfg.Workdir, defaultSkillsDir)
	log.Info().Str("workdir", cfg.Workdir).Msg("projects_filesystem_backend_initialized")
}

func (a *app) initMetrics(ctx context.Context, cfg *config.Config) {
	// The desktop log viewer follows the actual persistent logger sink,
	// including startup and standard-library logs, independently of telemetry.
	if path := strings.TrimSpace(cfg.LogPath); path != "" {
		a.logMetrics = append(a.logMetrics, newFileLogMetrics(path, cfg.Obs.Local.MaxLogs))
	}
	if cfg.Obs.Local.IsEnabled() {
		metricsWindow := time.Duration(cfg.Obs.Local.MetricsWindowMinutes) * time.Minute
		memory.ConfigureLocalTelemetry(memory.LocalTelemetryConfig{
			Enabled:   true,
			MaxEvents: cfg.Obs.Local.MaxLogs,
			Retention: metricsWindow,
		})
		processLogs := newProcessLogMetrics(cfg.Obs.Local.MaxLogs)
		observability.AddLogWriter(processLogs)
		a.tokenMetrics = append(a.tokenMetrics, processTokenMetrics{})
		a.memoryMetrics = append(a.memoryMetrics, processMemoryMetrics{})
		a.traceMetrics = append(a.traceMetrics, processTraceMetrics{})
		a.logMetrics = append(a.logMetrics, processLogs)
	} else {
		memory.ConfigureLocalTelemetry(memory.LocalTelemetryConfig{Enabled: false})
	}

	if strings.TrimSpace(cfg.Obs.ClickHouse.DSN) == "" {
		return
	}

	if err := ensureClickHouseTables(ctx, cfg.Obs.ClickHouse); err != nil {
		log.Warn().Err(err).Msg("failed to ensure clickhouse tables")
	}

	if tm, err := newClickHouseTokenMetrics(ctx, cfg.Obs.ClickHouse); err != nil {
		log.Warn().Err(err).Msg("clickhouse metrics disabled")
	} else if tm != nil {
		a.tokenMetrics = append([]tokenMetricsProvider{tm}, a.tokenMetrics...)
	}

	if mm, err := newClickHouseMemoryMetrics(ctx, cfg.Obs.ClickHouse); err != nil {
		log.Warn().Err(err).Msg("clickhouse memory metrics disabled")
	} else if mm != nil {
		a.memoryMetrics = append([]memoryMetricsProvider{mm}, a.memoryMetrics...)
	}

	if chTraces, err := newClickHouseTraceMetrics(ctx, cfg.Obs.ClickHouse, cfg.Obs.ServiceName); err != nil {
		log.Warn().Err(err).Msg("clickhouse trace queries disabled")
	} else if chTraces != nil {
		a.traceMetrics = append([]traceMetricsProvider{chTraces}, a.traceMetrics...)
		a.runMetrics = newClickHouseRunMetrics(chTraces)
	}

	if chLogs, err := newClickHouseLogMetrics(ctx, cfg.Obs.ClickHouse); err != nil {
		log.Warn().Err(err).Msg("clickhouse log queries disabled")
	} else if chLogs != nil {
		// ClickHouse is a persistent fallback. The process-local provider is the
		// live Manifold logger and must remain first for the Overview dashboard.
		a.logMetrics = append(a.logMetrics, chLogs)
	}
}
