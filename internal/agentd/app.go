package agentd

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/auth"
	"manifold/internal/browser"
	codeqaservice "manifold/internal/codeqa/service"
	"manifold/internal/config"
	"manifold/internal/constitution"
	"manifold/internal/durable"
	"manifold/internal/fleet"
	"manifold/internal/judgment"
	llmpkg "manifold/internal/llm"
	"manifold/internal/mcpclient"
	persist "manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/playground"
	"manifold/internal/projects"
	"manifold/internal/providerauth"
	ragservice "manifold/internal/rag/service"
	"manifold/internal/signals"
	"manifold/internal/specialists"
	"manifold/internal/tools"
	agenttools "manifold/internal/tools/agents"
	clitool "manifold/internal/tools/cli"
	tooldiscovery "manifold/internal/tools/discovery"
	terminaltool "manifold/internal/tools/terminal"
	transitdomain "manifold/internal/transit"
	"manifold/internal/trust"
	warppservice "manifold/internal/warpp/service"
	"manifold/internal/workspaces"
)

const systemUserID int64 = 0

const (
	defaultEvolvingPersistDebounce = 250 * time.Millisecond
	defaultEvolvingSessionTTL      = time.Hour
	defaultEvolvingJanitorInterval = 15 * time.Minute
)

type app struct {
	power                   systemPower
	liveChats               atomic.Int64
	frame                   *frameObserver
	stopRuntime             context.CancelFunc
	janitors                sync.WaitGroup
	runtimeStarted          time.Time
	recorder                signals.Recorder
	zeroMemPolicy           atomic.Pointer[string]
	projectReuseOverride    atomic.Pointer[bool]
	shadowConfig            *config.EvolvingMemoryConfig
	runtimeCtx              context.Context
	shadowWrites            *shadowWriteWorker
	memoryJudgments         judgment.Service
	chatTerminals           *ChatTerminals
	chatProjectMu           sync.Mutex
	settingsMu              sync.Mutex
	primaryConnection       *primaryConnection
	verifyingSetup          atomic.Bool
	desktopSettings         *desktopSettings
	summaryInstructions     atomic.Pointer[string]
	ttsOverride             atomic.Pointer[config.TTSConfig]
	sttOverride             atomic.Pointer[config.STTConfig]
	decisionsOverride       atomic.Pointer[config.DecisionsConfig]
	cfg                     *config.Config
	primaryCredentialStore  PrimaryCredentialStore
	providerAuth            *providerauth.Manager
	singleUser              bool
	accessToken             string
	httpClient              *http.Client
	bornInstaller           bornInstaller
	bornTTS                 bornTTSHolder
	moonshineSTT            moonshineHolder
	mgr                     *databases.Manager
	llm                     llmpkg.Provider
	baseToolRegistry        tools.Registry
	toolRegistry            tools.Registry
	toolIndex               *tooldiscovery.ToolIndex
	specRegistry            *specialists.Registry
	specRegMu               sync.RWMutex
	userSpecRegs            map[int64]*specialists.Registry
	summaryLLM              llmpkg.Provider
	durableStore            durable.Store
	durableClient           *durable.Client
	durableRegistry         *durable.Registry
	durableWorker           *durable.Worker
	warpp                   *warppservice.Service
	localWorkflows          localWorkflows
	warppPublishedToolNames []string
	codeQARuntime           *codeQARuntime
	codeQAService           *codeqaservice.Service
	massRuntime             *massRuntime
	cliExecutor             *clitool.ExecutorImpl
	chromeBrowser           *browser.Chrome
	browserChat             *browser.Chat
	safariHealth            browser.SafariHealth
	safariSessions          *browser.SafariSessions
	terminalManager         *terminaltool.Manager
	commandPolicyMu         sync.Mutex
	evolvingMu              sync.RWMutex
	userEvolving            map[int64]map[string]*memory.EvolvingMemory
	evolvingLastUsed        map[int64]map[string]time.Time
	evolvingCfg             memory.EvolvingMemoryConfig
	evolvingSessionTTL      time.Duration
	rememMaxInnerSteps      int
	beliefLLM               llmpkg.Provider
	beliefChangesOnce       sync.Once
	beliefChanges           *belief.NotifyingStore
	// beliefSystemPrompt overrides the built-in belief distiller system text when set.
	beliefSystemPrompt string
	// evolvingSystemPrompt overrides the built-in ReMem system text when set.
	evolvingSystemPrompt string
	beliefModel          string
	engine               *agent.Engine
	agentCallTool        *agenttools.AgentCallTool
	chatStore            persist.ChatStore
	activityStore        persist.SpecialistActivityStore
	llmRequestStore      persist.LLMRequestStore
	chatMemory           *memory.Manager
	runs                 *runStore
	inputRequests        *inputRequestBroker
	playgroundHandler    http.Handler
	playgroundService    *playground.Service
	projectsService      projects.ProjectService
	workspaceManager     workspaces.WorkspaceManager
	warppToolMu          sync.Mutex
	authStore            *auth.Store
	authProvider         auth.Provider
	specStore            persist.SpecialistsStore
	teamStore            persist.SpecialistTeamsStore
	namedSecretsStore    persist.NamedSecretsStore
	mcpStore             persist.MCPStore
	projectSelectionMu   sync.Mutex
	userPrefsStore       persist.UserPreferencesStore
	commandPolicyStore   persist.CommandPolicyStore
	mcpManager           *mcpclient.Manager
	mcpPool              *mcpclient.MCPServerPool
	startupMCPOAuthIDs   []int64
	mcpOAuthStateMu      sync.Mutex
	mcpOAuthStates       map[string]pendingMCPOAuthState
	mcpOAuthCompleted    func(serverID int64)
	listenAddr           string
	publicURL            string
	tokenMetrics         []tokenMetricsProvider
	memoryMetrics        []memoryMetricsProvider
	traceMetrics         []traceMetricsProvider
	runMetrics           *clickhouseRunMetrics
	logMetrics           []logMetricsProvider
	transitService       *transitdomain.Service
	ragService           *ragservice.Service
	pulseRuntime         *pulseRuntime
	fleetBus             *fleet.Bus
	trustService         *trust.Service
	constitutionSvc      *constitution.Service
	zeroMemSvc           *zeroMemService
	authPool             *pgxpool.Pool
}

type tokenMetricsProvider interface {
	TokenTotals(ctx context.Context, window time.Duration) ([]llmpkg.TokenTotal, time.Duration, error)
	TokenTotalsForUser(ctx context.Context, userID int64, window time.Duration) ([]llmpkg.TokenTotal, time.Duration, error)
	Source() string
}

type searchIndexerAdapter struct{ search databases.FullTextSearch }

func (a searchIndexerAdapter) Index(ctx context.Context, id string, text string, metadata map[string]string) error {
	return a.search.Index(ctx, id, text, metadata)
}

func (a searchIndexerAdapter) Remove(ctx context.Context, id string) error {
	return a.search.Remove(ctx, id)
}

func (a searchIndexerAdapter) Search(ctx context.Context, query string, limit int) ([]transitdomain.SearchIndexResult, error) {
	results, err := a.search.Search(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]transitdomain.SearchIndexResult, 0, len(results))
	for _, result := range results {
		out = append(out, transitdomain.SearchIndexResult{
			ID:       result.ID,
			Score:    result.Score,
			Snippet:  result.Snippet,
			Text:     result.Text,
			Metadata: result.Metadata,
		})
	}
	return out, nil
}

type vectorIndexerAdapter struct{ vector databases.VectorStore }

func (a vectorIndexerAdapter) Upsert(ctx context.Context, id string, vector []float32, metadata map[string]string) error {
	return a.vector.Upsert(ctx, id, vector, metadata)
}

func (a vectorIndexerAdapter) Delete(ctx context.Context, id string) error {
	return a.vector.Delete(ctx, id)
}

func (a vectorIndexerAdapter) SimilaritySearch(ctx context.Context, vector []float32, k int, filter map[string]string) ([]transitdomain.VectorIndexResult, error) {
	results, err := a.vector.SimilaritySearch(ctx, vector, k, filter)
	if err != nil {
		return nil, err
	}
	out := make([]transitdomain.VectorIndexResult, 0, len(results))
	for _, result := range results {
		out = append(out, transitdomain.VectorIndexResult{
			ID:       result.ID,
			Score:    result.Score,
			Metadata: result.Metadata,
		})
	}
	return out, nil
}
