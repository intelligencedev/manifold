package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"manifold/internal/config"
	"manifold/internal/warpp"
)

var (
	// ErrNotFound indicates the requested record does not exist.
	ErrNotFound = errors.New("persistence: not found")
	// ErrForbidden indicates the caller is not authorized to access the record.
	ErrForbidden = errors.New("persistence: forbidden")
	// ErrRevisionConflict indicates optimistic concurrency failure (stale revision).
	ErrRevisionConflict = errors.New("persistence: revision conflict")
)

// Store is a placeholder for transcripts/state persistence.
type Store any

// UserPreferences represents a user's persistent settings.
type UserPreferences struct {
	UserID          int64     `json:"userId"`
	ActiveProjectID string    `json:"activeProjectId,omitempty"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// UserPreferencesStore persists user-specific preferences (e.g., active project).
type UserPreferencesStore interface {
	// Init creates the table if it doesn't exist.
	Init(ctx context.Context) error
	// Get retrieves preferences for a user. Returns zero-value if not found.
	Get(ctx context.Context, userID int64) (UserPreferences, error)
	// SetActiveProject updates the user's active project selection.
	SetActiveProject(ctx context.Context, userID int64, projectID string) error
}

// CommandPolicyStore persists command execution policy rules.
type CommandPolicyStore interface {
	Init(ctx context.Context) error
	ListRules(ctx context.Context, userID int64) ([]config.ExecCommandRule, error)
	UpsertRule(ctx context.Context, userID int64, rule config.ExecCommandRule) (config.ExecCommandRule, error)
	GetSessionOverride(ctx context.Context, userID int64, sessionID string) (CommandPolicySessionOverride, bool, error)
	SetSessionAllowAll(ctx context.Context, userID int64, sessionID string, allow bool) error
	DeleteSessionOverride(ctx context.Context, userID int64, sessionID string) error
}

// CommandPolicySessionOverride stores session-scoped command policy choices.
type CommandPolicySessionOverride struct {
	UserID           int64     `json:"userId"`
	SessionID        string    `json:"sessionId"`
	AllowAllCommands bool      `json:"allowAllCommands"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// PulseRoom stores per-scope automation settings for scheduled agent runs.
type PulseRoom struct {
	RoomID               string    `json:"roomId"`
	RouteTarget          string    `json:"routeTarget,omitempty"`
	ProjectID            string    `json:"projectId,omitempty"`
	Enabled              bool      `json:"enabled"`
	Revision             int64     `json:"revision"`
	ActiveClaimToken     string    `json:"activeClaimToken,omitempty"`
	ActiveClaimUntil     time.Time `json:"activeClaimUntil"`
	LastPulseAttemptAt   time.Time `json:"lastPulseAttemptAt"`
	LastPulseCompletedAt time.Time `json:"lastPulseCompletedAt"`
	LastPulseSummary     string    `json:"lastPulseSummary,omitempty"`
	LastPulseError       string    `json:"lastPulseError,omitempty"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

// PulseTask stores a recurring automated agent run.
type PulseTask struct {
	ID                  string    `json:"id"`
	RoomID              string    `json:"roomId"`
	RouteTarget         string    `json:"routeTarget,omitempty"`
	Title               string    `json:"title"`
	Prompt              string    `json:"prompt"`
	ScheduleType        string    `json:"scheduleType,omitempty"`
	IntervalSeconds     int       `json:"intervalSeconds"`
	SpecificTime        string    `json:"specificTime,omitempty"`
	SpecificAt          time.Time `json:"specificAt"`
	Enabled             bool      `json:"enabled"`
	LastRunAt           time.Time `json:"lastRunAt"`
	LastResultSummary   string    `json:"lastResultSummary,omitempty"`
	ActiveDurableTaskID string    `json:"activeDurableTaskId,omitempty"`
	LastDurableTaskID   string    `json:"lastDurableTaskId,omitempty"`
	CreatedAt           time.Time `json:"createdAt"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

type RoomPulseCompletion struct {
	RoomID        string
	RouteTarget   string
	Token         string
	DurableTaskID string
	CompletedAt   time.Time
	Summary       string
	Error         string
	DueTaskIDs    []string
}

// PulseStore persists scope-scoped automation tasks used by the pulse loop.
type PulseStore interface {
	Init(ctx context.Context) error
	EnsureRoom(ctx context.Context, roomID, routeTarget string) (PulseRoom, error)
	GetRoom(ctx context.Context, roomID, routeTarget string) (PulseRoom, error)
	ListRooms(ctx context.Context, routeTarget string) ([]PulseRoom, error)
	UpsertRoom(ctx context.Context, room PulseRoom) (PulseRoom, error)
	ListTasks(ctx context.Context, roomID, routeTarget string) ([]PulseTask, error)
	UpsertTask(ctx context.Context, task PulseTask) (PulseTask, error)
	MarkTaskRunQueued(ctx context.Context, roomID, routeTarget, taskID, durableTaskID string) (PulseTask, error)
	DeleteTask(ctx context.Context, roomID, routeTarget, taskID string) error
	ClaimRoom(ctx context.Context, roomID, routeTarget, token string, leaseUntil time.Time) (bool, error)
	ClearRoomClaim(ctx context.Context, roomID, routeTarget string) error
	CompleteRoomPulse(ctx context.Context, completion RoomPulseCompletion) error
}

// NamedSecret is a user-managed secret referenced by name (for example an API key).
// Value is only populated on write requests; list/get responses never include it.
type NamedSecret struct {
	ID          int64     `json:"id"`
	UserID      int64     `json:"userId"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Value       string    `json:"value,omitempty"`
	HasValue    bool      `json:"hasValue"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// NamedSecretsStore persists encrypted named secrets for a user.
type NamedSecretsStore interface {
	Init(ctx context.Context) error
	List(ctx context.Context, userID int64) ([]NamedSecret, error)
	Get(ctx context.Context, userID int64, name string) (NamedSecret, bool, error)
	// GetValue returns the decrypted secret value for runtime use.
	GetValue(ctx context.Context, userID int64, name string) (string, bool, error)
	// Upsert creates or updates a secret. An empty value preserves the existing ciphertext.
	Upsert(ctx context.Context, userID int64, secret NamedSecret, value string) (NamedSecret, error)
	Delete(ctx context.Context, userID int64, name string) error
}

// Specialist represents a stored specialist configuration for CRUD.
type Specialist struct {
	ID          int64  `json:"id"`
	UserID      int64  `json:"userId"`
	Name        string `json:"name"`
	Provider    string `json:"provider"`
	Description string `json:"description"`
	BaseURL     string `json:"baseURL"`
	APIKey      string `json:"apiKey"`
	// APIKeySecret is the name of a NamedSecret used instead of an inline API key.
	APIKeySecret string `json:"apiKeySecret,omitempty"`
	Model        string `json:"model"`
	// SummaryContextWindowTokens overrides the summary context window size (in tokens)
	// for this specialist. Zero means use the global fallback.
	SummaryContextWindowTokens int                `json:"summaryContextWindowTokens"`
	EnableTools                bool               `json:"enableTools"`
	RequestInfoEnabled         *bool              `json:"requestInfoEnabled,omitempty"`
	ImageGeneration            bool               `json:"imageGeneration"`
	VideoGeneration            bool               `json:"videoGeneration"`
	AutoDiscover               *bool              `json:"autoDiscover,omitempty"`
	Paused                     bool               `json:"paused"`
	AllowTools                 []string           `json:"allowTools"`
	ReasoningEffort            string             `json:"reasoningEffort"`
	System                     string             `json:"system"`
	PromptID                   string             `json:"promptId,omitempty"`
	PromptVersionID            string             `json:"promptVersionId,omitempty"`
	ExtraHeaders               map[string]string  `json:"extraHeaders"`
	ExtraParams                map[string]any     `json:"extraParams"`
	Teams                      []string           `json:"teams,omitempty"`
	Harness                    *SpecialistHarness `json:"harness,omitempty"`
	// CredentialsUnavailable is true only on display-safe responses when
	// persisted credentials cannot be decrypted with the active key.
	CredentialsUnavailable bool `json:"credentialsUnavailable,omitempty"`
}

// SpecialistHarness stores per-specialist Forge harness overrides.
type SpecialistHarness struct {
	Enabled           bool                                       `json:"enabled"`
	Mode              string                                     `json:"mode"`
	RescueEnabled     bool                                       `json:"rescueEnabled"`
	MaxRetriesPerStep int                                        `json:"maxRetriesPerStep"`
	MaxToolErrors     int                                        `json:"maxToolErrors"`
	TerminalTools     []string                                   `json:"terminalTools"`
	RequiredSteps     []string                                   `json:"requiredSteps"`
	ToolPrerequisites map[string][]SpecialistHarnessPrerequisite `json:"toolPrerequisites"`
	Compact           SpecialistHarnessCompact                   `json:"compact"`
}

// SpecialistHarnessPrerequisite requires one successful tool call before another tool can run.
type SpecialistHarnessPrerequisite struct {
	Tool     string `json:"tool"`
	MatchArg string `json:"matchArg"`
}

// SpecialistHarnessCompact stores per-specialist harness compaction overrides.
type SpecialistHarnessCompact struct {
	Enabled         bool      `json:"enabled"`
	KeepRecentSteps int       `json:"keepRecentSteps"`
	PhaseThresholds []float64 `json:"phaseThresholds"`
}

// SpecialistTeam represents a team of specialists with one member selected as orchestrator.
type SpecialistTeam struct {
	ID               int64      `json:"id"`
	UserID           int64      `json:"userId"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	OrchestratorName string     `json:"orchestratorName"`
	Orchestrator     Specialist `json:"orchestrator"`
	Members          []string   `json:"members"`
	CreatedAt        time.Time  `json:"createdAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
}

// SpecialistsStore defines CRUD over specialists.
type SpecialistsStore interface {
	Init(ctx context.Context) error
	List(ctx context.Context, userID int64) ([]Specialist, error)
	ListForDisplay(ctx context.Context, userID int64) ([]Specialist, error)
	GetByName(ctx context.Context, userID int64, name string) (Specialist, bool, error)
	GetForDisplay(ctx context.Context, userID int64, name string) (Specialist, bool, error)
	Upsert(ctx context.Context, userID int64, s Specialist) (Specialist, error)
	Delete(ctx context.Context, userID int64, name string) error
}

// SpecialistTeamsStore defines CRUD over specialist teams and memberships.
type SpecialistTeamsStore interface {
	Init(ctx context.Context) error
	List(ctx context.Context, userID int64) ([]SpecialistTeam, error)
	GetByName(ctx context.Context, userID int64, name string) (SpecialistTeam, bool, error)
	Upsert(ctx context.Context, userID int64, g SpecialistTeam) (SpecialistTeam, error)
	Delete(ctx context.Context, userID int64, name string) error
	AddMember(ctx context.Context, userID int64, teamName string, specialistName string) error
	RemoveMember(ctx context.Context, userID int64, teamName string, specialistName string) error
	ListMemberships(ctx context.Context, userID int64) (map[string][]string, error)
}

const (
	ChatSessionKindChat  = "chat"
	ChatSessionKindPulse = "pulse"
)

// ChatSession represents a persisted conversation with metadata for display.
type ChatSession struct {
	ID                    string    `json:"id"`
	Name                  string    `json:"name"`
	Kind                  string    `json:"kind"`
	UserID                *int64    `json:"userId,omitempty"`
	CreatedAt             time.Time `json:"createdAt"`
	UpdatedAt             time.Time `json:"updatedAt"`
	LastMessagePreview    string    `json:"lastMessagePreview"`
	MessageCount          int       `json:"messageCount"`
	Model                 string    `json:"model"`
	Summary               string    `json:"summary"`
	SummarizedCount       int       `json:"summarizedCount"`
	ProjectID             string    `json:"projectId,omitempty"`
	MemoryEnabled         bool      `json:"memoryEnabled"`
	EvolvingMemoryEnabled bool      `json:"evolvingMemoryEnabled"`
	BeliefMemoryEnabled   bool      `json:"beliefMemoryEnabled"`
	ZeroMemEnabled        bool      `json:"zeroMemEnabled"`
	CommandPolicyAllowAll bool      `json:"commandPolicyAllowAll"`
	ActiveSpecialist      string    `json:"activeSpecialist,omitempty"`
	ActiveTeam            string    `json:"activeTeam,omitempty"`
	Pinned                bool      `json:"pinned"`
}

// ChatMessage is a single turn within a chat session.
type ChatMessage struct {
	ID              string    `json:"id"`
	SessionID       string    `json:"sessionId"`
	Role            string    `json:"role"`
	Content         string    `json:"content"`
	CreatedAt       time.Time `json:"createdAt"`
	DurationMs      *int64    `json:"durationMs,omitempty"`
	LLMRequestCount int       `json:"llmRequestCount,omitempty"`
	// Optional, not persisted: used to hydrate tool calls for the UI.
	Title    string `json:"title,omitempty"`
	ToolArgs string `json:"toolArgs,omitempty"`
	ToolID   string `json:"toolId,omitempty"`
}

// LLMRequest captures the exact redacted context sent to an LLM provider for a
// single model call.
type LLMRequest struct {
	ID                  string          `json:"id"`
	SessionID           string          `json:"sessionId"`
	UserID              *int64          `json:"userId,omitempty"`
	RunID               string          `json:"runId,omitempty"`
	MessageID           string          `json:"messageId,omitempty"`
	ParentUserMessageID string          `json:"parentUserMessageId,omitempty"`
	CallID              string          `json:"callId,omitempty"`
	ParentCallID        string          `json:"parentCallId,omitempty"`
	SpecialistID        string          `json:"specialistId,omitempty"`
	Provider            string          `json:"provider,omitempty"`
	Model               string          `json:"model"`
	InputTokens         int             `json:"inputTokens,omitempty"`
	OutputTokens        int             `json:"outputTokens,omitempty"`
	MaxContextTokens    int             `json:"maxContextTokens,omitempty"`
	Payload             json.RawMessage `json:"payload"`
	Redacted            bool            `json:"redacted"`
	CreatedAt           time.Time       `json:"createdAt"`
}

// LLMRequestStore persists inspectable LLM request snapshots for chat sessions.
type LLMRequestStore interface {
	// CountPageRequests counts requests for assistant turns in a contiguous, oldest-first page.
	CountPageRequests(ctx context.Context, userID *int64, sessionID string, page []ChatMessage) (map[string]int, error)
	Init(ctx context.Context) error
	AppendLLMRequest(ctx context.Context, req LLMRequest) error
	ListLLMRequestsForMessage(ctx context.Context, userID *int64, sessionID string, messageID string) ([]LLMRequest, error)
	GetLLMRequest(ctx context.Context, userID *int64, id string) (LLMRequest, error)
	DeleteSessionLLMRequests(ctx context.Context, userID *int64, sessionID string) error
}

type ChatDeleteAfterRequest struct {
	UserID            *int64
	SessionID         string
	MessageID         string
	Inclusive         bool
	RelatedMessageIDs []string
	ResetSummary      bool
}

// ChatStore persists chat sessions and messages.
type ChatStore interface {
	Init(ctx context.Context) error
	EnsureSession(ctx context.Context, userID *int64, id string, name string) (ChatSession, error)
	EnsureSessionKind(ctx context.Context, userID *int64, id string, name string, kind string) (ChatSession, error)
	ListSessions(ctx context.Context, userID *int64) ([]ChatSession, error)
	ListSessionsByKind(ctx context.Context, userID *int64, kind string) ([]ChatSession, error)
	GetSession(ctx context.Context, userID *int64, id string) (ChatSession, error)
	CreateSession(ctx context.Context, userID *int64, name string) (ChatSession, error)
	CreateSessionKind(ctx context.Context, userID *int64, name string, kind string) (ChatSession, error)
	RenameSession(ctx context.Context, userID *int64, id, name string) (ChatSession, error)
	SetSessionProject(ctx context.Context, userID *int64, id, projectID string) (ChatSession, error)
	SetSessionMemorySettings(ctx context.Context, userID *int64, id string, memoryEnabled bool, evolvingMemoryEnabled bool, beliefMemoryEnabled bool, zeroMemEnabled bool) (ChatSession, error)
	SetSessionActiveTarget(ctx context.Context, userID *int64, id string, activeSpecialist string, activeTeam string) (ChatSession, error)
	SetSessionPinned(ctx context.Context, userID *int64, id string, pinned bool) (ChatSession, error)
	DeleteSession(ctx context.Context, userID *int64, id string) error
	ListMessages(ctx context.Context, userID *int64, sessionID string, limit int) ([]ChatMessage, error)
	DeleteMessage(ctx context.Context, userID *int64, sessionID string, messageID string) error
	DeleteMessagesAfter(ctx context.Context, userID *int64, sessionID string, messageID string, inclusive bool) error
	AppendMessages(ctx context.Context, userID *int64, sessionID string, messages []ChatMessage, preview string, model string) error
	AppendMessagesOnce(ctx context.Context, userID *int64, sessionID string, messages []ChatMessage, preview string, model string) error
	UpdateSummary(ctx context.Context, userID *int64, sessionID string, summary string, summarizedCount int) error
}

// SpecialistActivityEntry captures one visible step in a delegated specialist run.
type SpecialistActivityEntry struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Title     string    `json:"title,omitempty"`
	Content   string    `json:"content,omitempty"`
	Args      string    `json:"args,omitempty"`
	Data      string    `json:"data,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// SpecialistActivityRecord persists the visible activity for a delegated specialist.
type SpecialistActivityRecord struct {
	ID                 string                    `json:"id"`
	SessionID          string                    `json:"sessionId"`
	UserID             *int64                    `json:"userId,omitempty"`
	RunID              string                    `json:"runId,omitempty"`
	AssistantMessageID string                    `json:"assistantMessageId,omitempty"`
	CallID             string                    `json:"callId"`
	ParentCallID       string                    `json:"parentCallId,omitempty"`
	Agent              string                    `json:"agent"`
	Team               string                    `json:"team,omitempty"`
	Model              string                    `json:"model,omitempty"`
	Prompt             string                    `json:"prompt,omitempty"`
	Depth              int                       `json:"depth"`
	Status             string                    `json:"status"`
	Content            string                    `json:"content,omitempty"`
	Entries            []SpecialistActivityEntry `json:"entries,omitempty"`
	ThoughtSummaries   []string                  `json:"thoughtSummaries,omitempty"`
	Error              string                    `json:"error,omitempty"`
	StartedAt          time.Time                 `json:"startedAt"`
	UpdatedAt          time.Time                 `json:"updatedAt"`
	FinishedAt         *time.Time                `json:"finishedAt,omitempty"`
}

// SpecialistActivityStore persists delegated specialist activity history per session.
type SpecialistActivityStore interface {
	Init(ctx context.Context) error
	ListSessionActivities(ctx context.Context, userID *int64, sessionID string) ([]SpecialistActivityRecord, error)
	UpsertSessionActivities(ctx context.Context, userID *int64, sessionID string, activities []SpecialistActivityRecord) error
	DeleteSessionActivities(ctx context.Context, userID *int64, sessionID string) error
	DeleteRunActivities(ctx context.Context, userID *int64, sessionID string, runID string) error
}

// WarppWorkflowRecord is the persisted representation of a WARPP workflow.
type WarppWorkflowRecord struct {
	UserID    int64          `json:"user_id"`
	Document  warpp.Document `json:"document"`
	Canvas    warpp.Canvas   `json:"canvas"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// WarppWorkflowStore persists WARPP workflows by workflow id.
type WarppWorkflowStore interface {
	Init(ctx context.Context) error
	ListWorkflows(ctx context.Context, userID int64) ([]WarppWorkflowRecord, error)
	GetWorkflow(ctx context.Context, userID int64, workflowID string) (WarppWorkflowRecord, bool, error)
	UpsertWorkflow(ctx context.Context, userID int64, record WarppWorkflowRecord) (WarppWorkflowRecord, bool, error)
	DeleteWorkflow(ctx context.Context, userID int64, workflowID string) error
}

// StudioProject is the persisted representation of a Studio song.
//
// Document carries the canonical project document. Name and ManifoldProjectID
// are denormalized out of it so listings do not have to parse every document,
// and so a document that fails to unmarshal after a schema change can still be
// listed and reported rather than disappearing.
type StudioProject struct {
	UserID            int64           `json:"user_id"`
	ProjectID         string          `json:"project_id"`
	ManifoldProjectID string          `json:"manifold_project_id"`
	Name              string          `json:"name"`
	Document          json.RawMessage `json:"document"`
	// Version increments on every write and is the optimistic-concurrency token.
	// A client or agent submitting a stale version is rejected rather than
	// silently overwriting a concurrent edit.
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ErrStudioVersionConflict reports a write against a stale version. Callers
// surface it as HTTP 409 so the client refetches and replays.
var ErrStudioVersionConflict = errors.New("studio: project version conflict")

// StudioAsset is one stored file belonging to a song.
//
// The bytes live on disk, content-addressed by SHA256 inside the owning
// Manifold project's directory; this row is the document's view of them, plus
// the metadata that would otherwise require re-reading the file.
type StudioAsset struct {
	ID        string `json:"id"`
	UserID    int64  `json:"user_id"`
	ProjectID string `json:"project_id"`
	SHA256    string `json:"sha256"`
	// Extension includes the leading dot and, with SHA256, names the file.
	Extension string `json:"extension"`
	Kind      string `json:"kind"`
	MIME      string `json:"mime"`
	Name      string `json:"name"`
	Bytes     int64  `json:"bytes"`

	DurationMS int `json:"duration_ms,omitempty"`
	SampleRate int `json:"sample_rate,omitempty"`
	Channels   int `json:"channels,omitempty"`

	// Provenance records how a generated asset came to be, so an AI result can
	// always be traced back to its prompt and provider.
	Provenance json.RawMessage `json:"provenance,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
}

// StudioAssetStore persists asset rows for a song.
type StudioAssetStore interface {
	Init(ctx context.Context) error
	ListAssets(ctx context.Context, userID int64, projectID string) ([]StudioAsset, error)
	GetAsset(ctx context.Context, userID int64, projectID, assetID string) (StudioAsset, bool, error)
	// GetAssetBySHA finds an existing row for identical content, so a
	// re-imported file reuses its asset rather than creating a duplicate id.
	GetAssetBySHA(ctx context.Context, userID int64, projectID, sha string) (StudioAsset, bool, error)
	CreateAsset(ctx context.Context, asset StudioAsset) (StudioAsset, error)
	DeleteAsset(ctx context.Context, userID int64, projectID, assetID string) (StudioAsset, bool, error)
	// CountAssetsBySHA reports how many rows still reference the same content.
	// The file may only be removed from disk when the last one goes.
	CountAssetsBySHA(ctx context.Context, userID int64, projectID, sha string) (int, error)
}

// StudioProjectStore persists Studio songs by project id, scoped to a user.
type StudioProjectStore interface {
	Init(ctx context.Context) error
	ListProjects(ctx context.Context, userID int64) ([]StudioProject, error)
	GetProject(ctx context.Context, userID int64, projectID string) (StudioProject, bool, error)
	CreateProject(ctx context.Context, userID int64, record StudioProject) (StudioProject, error)
	// ReplaceProject writes a new document. expectedVersion must match the
	// stored version or ErrStudioVersionConflict is returned.
	ReplaceProject(ctx context.Context, userID int64, record StudioProject, expectedVersion int64) (StudioProject, error)
	DeleteProject(ctx context.Context, userID int64, projectID string) (bool, error)
}

// MCPServer represents a stored MCP server configuration.
type MCPServer struct {
	ID               int64             `json:"id"`
	UserID           int64             `json:"userId"`
	Name             string            `json:"name"`
	Command          string            `json:"command"`
	Args             []string          `json:"args"`
	Env              map[string]string `json:"env"`
	URL              string            `json:"url"`
	Headers          map[string]string `json:"headers"`
	BearerToken      string            `json:"bearerToken"`
	Origin           string            `json:"origin"`
	ProtocolVersion  string            `json:"protocolVersion"`
	KeepAliveSeconds int               `json:"keepAliveSeconds"`
	Disabled         bool              `json:"disabled"`

	OAuthProvider     string    `json:"oauthProvider"`
	OAuthClientID     string    `json:"oauthClientId"`
	OAuthClientSecret string    `json:"oauthClientSecret"`
	OAuthAccessToken  string    `json:"-"`
	OAuthRefreshToken string    `json:"-"`
	OAuthExpiresAt    time.Time `json:"-"`
	OAuthScopes       []string  `json:"oauthScopes"`
}

// MCPStore defines CRUD over MCP servers.
type MCPStore interface {
	Init(ctx context.Context) error
	List(ctx context.Context, userID int64) ([]MCPServer, error)
	GetByName(ctx context.Context, userID int64, name string) (MCPServer, bool, error)
	Upsert(ctx context.Context, userID int64, s MCPServer) (MCPServer, error)
	Delete(ctx context.Context, userID int64, name string) error
}

// Project represents a project stored in the database.
// This is the authoritative metadata record for projects stored on disk.
type Project struct {
	ID        string    `json:"id"`
	UserID    int64     `json:"userId"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Revision is an optimistic concurrency control token.
	// It must be passed to Update operations and is checked for conflicts.
	Revision int64 `json:"revision"`
	// Bytes is the total size of all files in the project (cached).
	Bytes int64 `json:"bytes"`
	// FileCount is the number of files in the project (cached).
	FileCount int `json:"fileCount"`
	// StorageBackend indicates where files are stored: "filesystem".
	StorageBackend string `json:"storageBackend,omitempty"`
}

// ProjectFile represents a file entry in the project_files index.
// This enables fast directory listing without expensive listing operations.
type ProjectFile struct {
	ProjectID string    `json:"projectId"`
	Path      string    `json:"path"`      // Full project-relative path (e.g., "src/main.go")
	Name      string    `json:"name"`      // Basename only (e.g., "main.go")
	IsDir     bool      `json:"isDir"`     // True if this is a directory entry
	Size      int64     `json:"size"`      // File size in bytes (0 for directories)
	ModTime   time.Time `json:"modTime"`   // Last modification time
	ETag      string    `json:"etag"`      // ETag or content hash for change detection
	UpdatedAt time.Time `json:"updatedAt"` // When this index entry was last updated
}

// ProjectsStore persists project metadata and optional file index.
type ProjectsStore interface {
	// Init creates tables/indexes if they don't exist.
	Init(ctx context.Context) error

	// Create inserts a new project. Returns the created project with ID and revision set.
	Create(ctx context.Context, userID int64, name string) (Project, error)

	// Get retrieves a project by ID. Returns ErrNotFound if not found.
	// Returns ErrForbidden if userID doesn't match the project owner.
	Get(ctx context.Context, userID int64, projectID string) (Project, error)

	// List returns all projects for a user, sorted by UpdatedAt desc, then Name asc.
	List(ctx context.Context, userID int64) ([]Project, error)

	// Update modifies project metadata. The project's Revision must match the current
	// database revision; otherwise ErrRevisionConflict is returned.
	// On success, the returned project has an incremented Revision.
	Update(ctx context.Context, p Project) (Project, error)

	// UpdateStats updates cached file count and byte totals.
	// This is a partial update that doesn't require revision checking.
	UpdateStats(ctx context.Context, projectID string, bytes int64, fileCount int) error

	// Delete removes a project and all associated file index entries.
	Delete(ctx context.Context, userID int64, projectID string) error

	// IndexFile upserts a file entry in the project file index.
	IndexFile(ctx context.Context, f ProjectFile) error

	// RemoveFileIndex removes a file entry from the index.
	RemoveFileIndex(ctx context.Context, projectID, path string) error

	// RemoveFileIndexPrefix removes all file entries under a path prefix (for directory deletes).
	RemoveFileIndexPrefix(ctx context.Context, projectID, pathPrefix string) error

	ListFiles(ctx context.Context, projectID, path string) ([]ProjectFile, error)

	// GetFile retrieves a single file index entry by exact path.
	GetFile(ctx context.Context, projectID, path string) (ProjectFile, error)
}
