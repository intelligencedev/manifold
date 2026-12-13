package agentd

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"strings"

	"github.com/rs/zerolog/log"

	decisionmem "manifold/internal/agent/memory/decision"
	"manifold/internal/browser"
	appcodeqa "manifold/internal/codeqa"
	codeqaservice "manifold/internal/codeqa/service"
	codeqastore "manifold/internal/codeqa/store"
	"manifold/internal/config"
	llmpkg "manifold/internal/llm"
	openaillm "manifold/internal/llm/openai"
	"manifold/internal/persistence/databases"
	"manifold/internal/rag/embedder"
	ragreranker "manifold/internal/rag/reranker"
	ragservice "manifold/internal/rag/service"
	"manifold/internal/tools"
	"manifold/internal/tools/cli"
	codeevolvetool "manifold/internal/tools/codeevolve"
	codeqatool "manifold/internal/tools/codeqa"
	decisiontools "manifold/internal/tools/decision"
	"manifold/internal/tools/filetool"
	"manifold/internal/tools/imagetool"
	"manifold/internal/tools/llmparallel"
	"manifold/internal/tools/multitool"
	"manifold/internal/tools/patchtool"
	pulsetool "manifold/internal/tools/pulse"
	ragtool "manifold/internal/tools/rag"
	terminaltool "manifold/internal/tools/terminal"
	"manifold/internal/tools/textsplitter"
	transittools "manifold/internal/tools/transit"
	"manifold/internal/tools/tts"
	"manifold/internal/tools/utility"
	"manifold/internal/tools/web"
	transitdomain "manifold/internal/transit"
)

type appTooling struct {
	registry        tools.Registry
	baseRegistry    tools.Registry
	cliExecutor     *cli.ExecutorImpl
	chromeBrowser   *browser.Chrome
	browserChat     *browser.Chat
	safariSessions  *browser.SafariSessions
	terminalManager *terminaltool.Manager
	codeQAService   *codeqaservice.Service
	transitService  *transitdomain.Service
	ragService      *ragservice.Service
}

func initAppTooling(ctx context.Context, cfg *config.Config, httpClient *http.Client, llm llmpkg.Provider, mgr databases.Manager) (appTooling, error) {
	toolRegistry := tools.NewRegistryWithLogging(cfg.LogPayloads)
	baseToolRegistry := toolRegistry
	var browserChat *browser.Chat
	if cfg.Browser.AllowsRoute("headless") {
		var err error
		browserChat, err = initBrowserChat(ctx, mgr.SQLite, cfg.Browser.Headless)
		if err != nil {
			return appTooling{}, fmt.Errorf("managed browser: %w", err)
		}
	}
	var chromeBrowser *browser.Chrome
	if !cfg.Auth.Enabled && cfg.Browser.AllowsRoute("chrome") && mgr.SQLite != nil {
		chromeBrowser = browser.NewChrome(mgr.SQLite, cfg.Browser.Chrome.Origins, cfg.Browser.ConnectedWrites && cfg.Browser.Chrome.Drafts)
	}
	var safariSessions *browser.SafariSessions
	if runtime.GOOS == "darwin" && !cfg.Auth.Enabled && cfg.Browser.AllowsRoute("safari") {
		safariSessions = browser.NewSafariSessions()
	}
	if chromeBrowser != nil || safariSessions != nil {
		toolRegistry.Register(browser.BrowserTool{Isolated: browserChat, Safari: safariSessions, Chrome: chromeBrowser})
	} else if browserChat != nil {
		toolRegistry.Register(browserChat)
	}
	exec := cli.NewExecutor(cfg.Exec, cfg.Workdir, cfg.OutputTruncateByte)
	terminalManager := terminaltool.NewManager(cfg.Exec, cfg.Workdir)
	codeQAService := initCodeQAService(ctx, cfg, exec, llm, mgr)

	registerBaseTools(baseToolOptions{
		cfg:              cfg,
		httpClient:       httpClient,
		mgr:              mgr,
		toolRegistry:     toolRegistry,
		baseToolRegistry: baseToolRegistry,
		exec:             exec,
		terminalManager:  terminalManager,
	})
	ragOpts, err := buildRAGOptions(ctx, cfg, httpClient, llm)
	if err != nil {
		return appTooling{}, err
	}
	registerRAGTools(toolRegistry, mgr, ragOpts)
	runtimeRAGService := ragservice.New(mgr, ragOpts...)
	if cfg.Magma.Enabled {
		runtimeRAGService.StartMagmaBackgroundWorkers(context.Background())
	}

	toolRegistry.Register(codeevolvetool.New(cfg, llm))
	toolRegistry.Register(codeqatool.NewJudge(cfg, codeQAService))
	toolRegistry.Register(codeqatool.NewRun(cfg, codeQAService))
	toolRegistry.Register(codeqatool.NewOptimize(cfg, codeQAService))
	transitSvc := initTransitService(cfg, mgr, runtimeRAGService, toolRegistry)
	registerDecisionTools(cfg, mgr, toolRegistry)
	var imageKey string
	if name := strings.TrimSpace(cfg.ImageTool.APIKeySecret); name != "" && mgr.NamedSecrets != nil {
		if value, ok, err := mgr.NamedSecrets.GetValue(ctx, systemUserID, name); err == nil && ok {
			imageKey = strings.TrimSpace(value)
		}
		if imageKey == "" {
			log.Warn().Msg("image_tool_secret_unresolved")
		}
	}
	registerImageTool(cfg, httpClient, llm, toolRegistry, imageKey)

	return appTooling{
		chromeBrowser:   chromeBrowser,
		browserChat:     browserChat,
		safariSessions:  safariSessions,
		registry:        toolRegistry,
		baseRegistry:    baseToolRegistry,
		cliExecutor:     exec,
		terminalManager: terminalManager,
		codeQAService:   codeQAService,
		transitService:  transitSvc,
		ragService:      runtimeRAGService,
	}, nil
}

func initCodeQAService(ctx context.Context, cfg *config.Config, exec cli.Executor, llm llmpkg.Provider, mgr databases.Manager) *codeqaservice.Service {
	codeQAOpts := appcodeqa.OptionsFromConfig(cfg.CodeQA, cfg.Workdir)
	codeQAStore := codeqastore.CodeQAStore(codeqastore.NewMemoryStore())
	if shouldUseSQLiteDefault(cfg, mgr) {
		sqliteStore := codeqastore.NewSQLiteStore(mgr.SQLite)
		if initErr := sqliteStore.Init(ctx); initErr != nil {
			log.Warn().Err(initErr).Msg("codeqa_sqlite_store_init_failed")
		} else {
			codeQAStore = sqliteStore
		}
	} else if strings.TrimSpace(cfg.Databases.DefaultDSN) != "" {
		if pool, poolErr := databases.OpenPool(ctx, cfg.Databases.DefaultDSN); poolErr != nil {
			log.Warn().Err(poolErr).Msg("codeqa_postgres_pool_open_failed")
		} else {
			pgStore := codeqastore.NewPostgresStore(pool)
			if initErr := pgStore.Init(ctx); initErr != nil {
				log.Warn().Err(initErr).Msg("codeqa_postgres_store_init_failed")
				pool.Close()
			} else {
				codeQAStore = pgStore
			}
		}
	}
	codeQARunner := appcodeqa.NewCLICommandRunner(exec, codeQAOpts.AllowedCommands).WithSandboxMode(cfg.Exec.Sandbox.EffectiveMode())
	return codeqaservice.New(codeQAOpts, codeQARunner, llm, codeQAStore)
}

func shouldUseSQLiteDefault(cfg *config.Config, mgr databases.Manager) bool {
	if mgr.SQLite == nil || cfg == nil {
		return false
	}
	backend := strings.ToLower(strings.TrimSpace(cfg.Databases.Backend))
	return backend == "sqlite" || strings.TrimSpace(cfg.Databases.DefaultDSN) == ""
}

type baseToolOptions struct {
	cfg              *config.Config
	httpClient       *http.Client
	mgr              databases.Manager
	toolRegistry     tools.Registry
	baseToolRegistry tools.Registry
	exec             cli.Executor
	terminalManager  *terminaltool.Manager
}

func registerBaseTools(opts baseToolOptions) {
	opts.toolRegistry.Register(cli.NewTool(opts.exec))
	opts.toolRegistry.Register(terminaltool.NewStartTool(opts.terminalManager))
	opts.toolRegistry.Register(terminaltool.NewReadTool(opts.terminalManager))
	opts.toolRegistry.Register(terminaltool.NewWriteTool(opts.terminalManager))
	opts.toolRegistry.Register(terminaltool.NewStopTool(opts.terminalManager))
	opts.toolRegistry.Register(terminaltool.NewListTool(opts.terminalManager))
	opts.toolRegistry.Register(web.NewScreenshotTool())
	opts.toolRegistry.Register(web.NewFetchTool(opts.mgr.Search))
	opts.toolRegistry.Register(patchtool.New(opts.cfg.Workdir))
	allowedRoots := []string{opts.cfg.Workdir}
	opts.toolRegistry.Register(filetool.NewListTool(allowedRoots))
	opts.toolRegistry.Register(filetool.NewReadTool(allowedRoots, opts.cfg.OutputTruncateByte))
	opts.toolRegistry.Register(filetool.NewWriteTool(allowedRoots, 0))
	opts.toolRegistry.Register(filetool.NewEditTool(allowedRoots, 0))
	opts.toolRegistry.Register(filetool.NewPatchTool(allowedRoots, 0))
	opts.toolRegistry.Register(filetool.NewDeleteTool(allowedRoots))
	opts.toolRegistry.Register(textsplitter.New())
	opts.toolRegistry.Register(utility.NewTextboxTool())
	opts.toolRegistry.Register(utility.NewAgentResponseTool())
	opts.toolRegistry.Register(pulsetool.New(opts.mgr.Pulse))
	opts.toolRegistry.Register(llmparallel.New(opts.httpClient, opts.cfg.LLMClient.OpenAI.BaseURL, opts.cfg.LLMClient.OpenAI.Model, opts.cfg.LLMClient.OpenAI.APIKey))
	opts.toolRegistry.Register(multitool.NewParallel(opts.baseToolRegistry, multitool.WithMaxParallel(opts.cfg.MaxToolParallelism)))
	opts.toolRegistry.Register(tts.New(*opts.cfg, opts.httpClient))
}

// shouldCheckEmbeddingReachability reports whether startup should fail-fast on an
// unreachable embedding endpoint. Embeddings are opt-in, and the check runs
// only after both embeddings and primary LLM credentials are configured.
func shouldCheckEmbeddingReachability(cfg *config.Config) bool {
	return cfg != nil && cfg.Embedding.Enabled && config.HasPrimaryLLMCredentials(cfg)
}

func buildRAGOptions(ctx context.Context, cfg *config.Config, httpClient *http.Client, llm llmpkg.Provider) ([]ragservice.Option, error) {
	var emb embedder.Embedder
	if cfg.Embedding.Enabled {
		emb = embedder.NewClient(cfg.Embedding, cfg.Databases.Vector.Dimensions)
	}
	if shouldCheckEmbeddingReachability(cfg) {
		if err := retryRemoteStartupCheck(ctx, "embedding", emb.Ping); err != nil {
			return nil, fmt.Errorf("embedding service reachability check failed: %w", err)
		}
	} else {
		log.Info().Bool("enabled", cfg.Embedding.Enabled).Msg("embedding reachability check skipped")
	}
	magmaCfg := cfg.Magma
	magmaLLM := llm
	if cfg.Magma.Enabled {
		// Specialist registry may be empty during early tooling bootstrap; callers
		// that need specialist binding re-resolve after initSpecialists.
		job, err := resolveMagmaMemoryLLM(cfg, llm, httpClient, nil)
		if err != nil {
			return nil, fmt.Errorf("build magma memory llm provider: %w", err)
		}
		if job.Provider != nil {
			magmaLLM = job.Provider
		}
		if job.Model != "" {
			magmaCfg.Consolidation.Model = job.Model
		}
		if instr := strings.TrimSpace(job.SystemPrompt); instr != "" {
			magmaCfg.Consolidation.Prompts.ConsolidationExtraction = instr
		}
		if instr := strings.TrimSpace(cfg.Memory.Instructions.MagmaIntentClassification); instr != "" {
			magmaCfg.Consolidation.Prompts.IntentClassification = instr
		}
		log.Info().
			Bool("enabled", true).
			Str("provider", job.ProviderName).
			Str("model", job.Model).
			Str("specialist", job.Specialist).
			Msg("magma_memory_llm_initialized")
	}
	ragOpts := []ragservice.Option{
		ragservice.WithEmbeddingConfig(cfg.Embedding),
		ragservice.WithMagmaConfig(magmaCfg),
		ragservice.WithMagmaLLM(magmaLLM),
	}
	ragOpts = append(ragOpts, ragservice.WithEmbedder(emb))
	if cfg.Reranking.Enabled {
		rr := ragreranker.NewClient(cfg.Reranking)
		if err := retryRemoteStartupCheck(ctx, "reranking", rr.Ping); err != nil {
			return nil, err
		}
		ragOpts = append(ragOpts, ragservice.WithReranker(rr))
	}
	return ragOpts, nil
}

func registerRAGTools(toolRegistry tools.Registry, mgr databases.Manager, ragOpts []ragservice.Option) {
	toolRegistry.Register(ragtool.NewIngestTool(mgr, ragOpts...))
	toolRegistry.Register(ragtool.NewRetrieveTool(mgr, ragOpts...))
	toolRegistry.Register(ragtool.NewMagmaLifecycleTool(mgr, ragOpts...))
}

func initTransitService(cfg *config.Config, mgr databases.Manager, runtimeRAGService *ragservice.Service, toolRegistry tools.Registry) *transitdomain.Service {
	// Transit is a core internal tool set. Register it whenever the database
	// manager provides its store; it must not be gated on optional YAML config.
	if cfg == nil || mgr.Transit == nil {
		return nil
	}
	var transitMagma transitdomain.MagmaSink
	if cfg.Magma.Enabled && runtimeRAGService != nil && runtimeRAGService.MagmaService() != nil {
		transitMagma = transitMagmaSink{service: runtimeRAGService.MagmaService(), workerCount: cfg.Magma.Consolidation.WorkerCount}
	}
	transitSvc := transitdomain.NewService(transitdomain.ServiceConfig{
		Store:              mgr.Transit,
		Search:             searchIndexerAdapter{search: mgr.Search},
		Vector:             vectorIndexerAdapter{vector: mgr.Vector},
		MagmaSink:          transitMagma,
		EmbeddingConfig:    cfg.Embedding,
		DefaultSearchLimit: cfg.Transit.DefaultSearchLimit,
		DefaultListLimit:   cfg.Transit.DefaultListLimit,
		MaxBatchSize:       cfg.Transit.MaxBatchSize,
		EnableVectorSearch: cfg.Transit.EnableVectorSearch,
	})
	toolRegistry.Register(transittools.NewCreateTool(transitSvc))
	toolRegistry.Register(transittools.NewGetTool(transitSvc))
	toolRegistry.Register(transittools.NewUpdateTool(transitSvc))
	toolRegistry.Register(transittools.NewDeleteTool(transitSvc))
	toolRegistry.Register(transittools.NewSearchTool(transitSvc))
	toolRegistry.Register(transittools.NewDiscoverTool(transitSvc))
	toolRegistry.Register(transittools.NewListKeysTool(transitSvc))
	toolRegistry.Register(transittools.NewListRecentTool(transitSvc))
	return transitSvc
}

func registerDecisionTools(cfg *config.Config, mgr databases.Manager, toolRegistry tools.Registry) {
	if cfg == nil || !cfg.Archaeology.Enabled || mgr.Decision == nil {
		return
	}
	service := &decisionmem.Service{Store: mgr.Decision, Belief: mgr.Belief}
	toolRegistry.Register(decisiontools.NewSearchTool(mgr.Decision))
	toolRegistry.Register(decisiontools.NewReconstructTool(service, mgr.Belief, mgr.Artifact))
	toolRegistry.Register(decisiontools.NewRecordTool(service))
	toolRegistry.Register(decisiontools.NewReviewTool(service))
}

func imageProviderConfig(chat config.OpenAIConfig, image config.ImageToolConfig, baseURL, imageKey string) config.OpenAIConfig {
	// Never forward provider credentials or custom headers to a different endpoint.
	normalize := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }
	if normalize(baseURL) != normalize(chat.BaseURL) || strings.TrimSpace(image.APIKeySecret) != "" {
		chat = config.OpenAIConfig{API: chat.API, Model: image.Model}
		if normalize(baseURL) == normalize(image.BaseURL) && normalize(baseURL) != "" {
			chat.APIKey = imageKey
		}
	}
	chat.BaseURL = baseURL
	return chat
}

func registerImageTool(cfg *config.Config, httpClient *http.Client, llm llmpkg.Provider, toolRegistry tools.Registry, imageKey string) {
	chat, image := cfg.LLMClient.OpenAI, cfg.ImageTool
	newProv := func(baseURL string) llmpkg.Provider {
		cfgCopy := imageProviderConfig(chat, image, baseURL, imageKey)
		return openaillm.New(cfgCopy, httpClient)
	}
	toolRegistry.Register(imagetool.NewDescribeTool(llm, cfg.Workdir, cfg.ImageTool.Model, cfg.ImageTool.BaseURL, newProv))
}
