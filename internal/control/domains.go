package control

import (
	"context"
	"encoding/json"
	"time"
)

// --- M3 & M4: Constrained Durable Execution, Sessions & Clarifications ---

// ExecutionGrant is the immutable authority snapshot passed into external execution.
type ExecutionGrant struct {
	PrincipalID        string
	PrincipalLabel     string
	GrantRevision      uint64
	MaxSteps           int
	AllowDelegation    bool
	MaxDelegationDepth int
}

// StartRunInput starts a constrained durable run against an authorized agent or team.
type StartRunInput struct {
	TargetType     string `json:"target_type,omitempty"` // "agent" (default) or "team"
	TargetName     string `json:"target_name"`
	ProjectID      string `json:"project_id"`
	Prompt         string `json:"prompt"`
	SessionID      string `json:"session_id,omitempty"`
	IdempotencyKey string `json:"idempotency_key"`
}

// RunSummary is the safe external status projection of a durable run.
type RunSummary struct {
	RunID      string     `json:"run_id"`
	SessionID  string     `json:"session_id,omitempty"`
	ProjectID  string     `json:"project_id,omitempty"`
	TargetType string     `json:"target_type"`
	TargetName string     `json:"target_name"`
	Status     string     `json:"status"`
	Result     string     `json:"result,omitempty"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
}

// RunEvent is a safe, redacted projection of one durable run event.
type RunEvent struct {
	Sequence  int64     `json:"sequence"`
	Type      string    `json:"type"`
	Summary   string    `json:"summary,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// RunEventPage is a paginated list of safe run events.
type RunEventPage struct {
	RunID        string     `json:"run_id"`
	Events       []RunEvent `json:"events"`
	NextSequence int64      `json:"next_sequence"`
	HasMore      bool       `json:"has_more"`
}

// WaitRunInput waits boundedly for a durable run to reach a terminal state.
type WaitRunInput struct {
	RunID          string `json:"run_id"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// SessionSummary is a safe projection of an externally owned chat session.
type SessionSummary struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ProjectID string    `json:"project_id,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SessionMessage is a safe projection of one chat message.
type SessionMessage struct {
	ID        string    `json:"id"`
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

// ClarificationAnswerInput supplies an answer to a clarification-only pending input request.
type ClarificationAnswerInput struct {
	RunID     string   `json:"run_id"`
	RequestID string   `json:"request_id"`
	Answer    string   `json:"answer,omitempty"`
	ChoiceIDs []string `json:"choice_ids,omitempty"`
}

// --- M5: Teams & Workflows ---

// TeamSummary is a safe projection of an agent team.
type TeamSummary struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Members     []string `json:"members"`
}

// TeamUpsertInput creates or updates an agent team (approval-gated).
type TeamUpsertInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Members     []string `json:"members"`
}

// WorkflowSummary is a safe projection of a WARPP workflow.
type WorkflowSummary struct {
	ID          string `json:"id"`
	Intent      string `json:"intent"`
	Description string `json:"description,omitempty"`
	StepCount   int    `json:"step_count"`
}

// WorkflowUpsertInput creates or updates a WARPP workflow definition (approval-gated).
type WorkflowUpsertInput struct {
	ID         string          `json:"id"`
	Definition json.RawMessage `json:"definition"`
}

// RunWorkflowInput invokes an authorized WARPP workflow with idempotency.
type RunWorkflowInput struct {
	WorkflowID     string         `json:"workflow_id"`
	Input          map[string]any `json:"input,omitempty"`
	IdempotencyKey string         `json:"idempotency_key"`
}

// --- M6: Settings Domains, Agents CRUD, Pulse, Memory & Project Files ---

// LoggingState is the revisioned logging configuration.
type LoggingState struct {
	Domain          string              `json:"domain"`
	Revision        uint64              `json:"revision"`
	ActiveLevel     string              `json:"active_level"`
	SavedLevel      string              `json:"saved_level"`
	RestartRequired bool                `json:"restart_required"`
	RestartFields   []string            `json:"restart_fields"`
	CommitStatus    PricingCommitStatus `json:"commit_status"`
}

// LoggingUpdateInput updates the live global log level.
type LoggingUpdateInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	Level            string `json:"level"`
	IdempotencyKey   string `json:"idempotency_key"`
}

// ExecutionSettingsSnapshot captures execution limits and sandbox mode.
type ExecutionSettingsSnapshot struct {
	MaxSteps           int    `json:"max_steps"`
	Sandbox            string `json:"sandbox"`
	MaxToolParallelism *int   `json:"max_tool_parallelism,omitempty"`
}

// ExecutionSettingsState is the revisioned execution configuration (restart-required).
type ExecutionSettingsState struct {
	Domain          string                    `json:"domain"`
	Revision        uint64                    `json:"revision"`
	Active          ExecutionSettingsSnapshot `json:"active"`
	Saved           ExecutionSettingsSnapshot `json:"saved"`
	RestartRequired bool                      `json:"restart_required"`
	RestartFields   []string                  `json:"restart_fields"`
	CommitStatus    PricingCommitStatus       `json:"commit_status"`
}

// ExecutionSettingsUpdateInput updates execution limits and/or sandbox mode.
type ExecutionSettingsUpdateInput struct {
	ExpectedRevision   uint64 `json:"expected_revision"`
	MaxSteps           int    `json:"max_steps"`
	Sandbox            string `json:"sandbox"`
	MaxToolParallelism *int   `json:"max_tool_parallelism,omitempty"`
	IdempotencyKey     string `json:"idempotency_key"`
}

// PromptsState exposes editable system/summary prompt override metadata and values.
type PromptsState struct {
	Domain          string              `json:"domain"`
	Revision        uint64              `json:"revision"`
	BaseSystem      string              `json:"base_system,omitempty"`
	SummaryPrompt   string              `json:"summary_prompt,omitempty"`
	RestartRequired bool                `json:"restart_required"`
	CommitStatus    PricingCommitStatus `json:"commit_status"`
}

// PromptsUpdateInput modifies built-in prompt overrides (approval-gated).
type PromptsUpdateInput struct {
	ExpectedRevision uint64  `json:"expected_revision"`
	BaseSystem       *string `json:"base_system,omitempty"`
	SummaryPrompt    *string `json:"summary_prompt,omitempty"`
	IdempotencyKey   string  `json:"idempotency_key"`
}

// DomainSettingsState is a safe redacted snapshot for additional settings domains
// (`connections`, `embeddings`, `browser`, `speech`, `memory`).
type DomainSettingsState struct {
	Domain          string              `json:"domain"`
	Revision        uint64              `json:"revision"`
	Settings        map[string]any      `json:"settings"`
	RestartRequired bool                `json:"restart_required"`
	RestartFields   []string            `json:"restart_fields"`
	CommitStatus    PricingCommitStatus `json:"commit_status"`
}

// AgentUpsertInput creates or updates an agent (approval-gated).
type AgentUpsertInput struct {
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Provider     string   `json:"provider"`
	Model        string   `json:"model"`
	BaseURL      string   `json:"base_url,omitempty"`
	APIKeySecret string   `json:"api_key_secret,omitempty"`
	System       string   `json:"system,omitempty"`
	EnableTools  bool     `json:"enable_tools"`
	AllowTools   []string `json:"allow_tools,omitempty"`
	Paused       bool     `json:"paused"`
}

// PulseTaskSummary is a safe projection of a scheduled Pulse task.
type PulseTaskSummary struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Schedule      string `json:"schedule"`
	Enabled       bool   `json:"enabled"`
	ProjectID     string `json:"project_id,omitempty"`
	Agent         string `json:"agent,omitempty"`
	LastRunID     string `json:"last_run_id,omitempty"`
	LastRunStatus string `json:"last_run_status,omitempty"`
}

// PulseTaskUpsertInput creates or updates a scheduled Pulse task (approval-gated).
type PulseTaskUpsertInput struct {
	ID        string `json:"id,omitempty"`
	Title     string `json:"title"`
	Prompt    string `json:"prompt"`
	Schedule  string `json:"schedule"`
	Enabled   bool   `json:"enabled"`
	ProjectID string `json:"project_id,omitempty"`
	Agent     string `json:"agent,omitempty"`
}

// BeliefSummary is a safe projection of a stored belief/memory item.
type BeliefSummary struct {
	ID         string    `json:"id"`
	Key        string    `json:"key"`
	Content    string    `json:"content"`
	Confidence float64   `json:"confidence"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ProjectFileEntry describes one file or directory inside an authorized project.
type ProjectFileEntry struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

// ProjectFileContent holds bounded UTF-8 text from an authorized project file.
type ProjectFileContent struct {
	ProjectID string `json:"project_id"`
	Path      string `json:"path"`
	Content   string `json:"content"`
	SHA256    string `json:"sha256"`
	Truncated bool   `json:"truncated"`
}

// --- M7: Privileged Integrations ---

// SecretMetadata describes a named secret without EVER exposing its plaintext value.
type SecretMetadata struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	HasValue    bool   `json:"has_value"`
}

// SecretUpsertInput rotates or creates a named secret (approval-gated, write-only).
type SecretUpsertInput struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Value       string `json:"value"`
}

// MCPServerMetadata is a redacted projection of an upstream MCP server.
type MCPServerMetadata struct {
	Name      string `json:"name"`
	Transport string `json:"transport"`
	URL       string `json:"url,omitempty"`
	Command   string `json:"command,omitempty"`
	Disabled  bool   `json:"disabled"`
	HasToken  bool   `json:"has_token"`
}

// MCPServerUpsertInput creates/updates an upstream MCP server definition (approval-gated).
type MCPServerUpsertInput struct {
	Name     string   `json:"name"`
	URL      string   `json:"url,omitempty"`
	Command  string   `json:"command,omitempty"`
	Args     []string `json:"args,omitempty"`
	Disabled bool     `json:"disabled"`
}

// MCPServerSchemaValidation reports pure structural validation (zero subprocess/network side effects).
type MCPServerSchemaValidation struct {
	Valid             bool   `json:"valid"`
	Transport         string `json:"transport,omitempty"`
	RequiresExecGrant bool   `json:"requires_exec_grant"`
	Error             string `json:"error,omitempty"`
}

// ProjectMountRequestInput requests mounting a local host directory (ALWAYS approval-gated).
type ProjectMountRequestInput struct {
	Name     string `json:"name"`
	RootPath string `json:"root_path"`
}

// FileChangeRecord describes a recorded file edit from an agent run.
type FileChangeRecord struct {
	Path      string `json:"path"`
	Operation string `json:"operation"`
	Before    string `json:"before,omitempty"`
	After     string `json:"after,omitempty"`
}

// FileUndoInput requests an atomic backend guarded undo of one project file.
type FileUndoInput struct {
	ProjectID      string `json:"project_id"`
	Path           string `json:"path"`
	ExpectedSHA256 string `json:"expected_sha256"`
	RestoreContent string `json:"restore_content"`
}

// FileUndoResult reports the outcome of a guarded file undo.
type FileUndoResult struct {
	ProjectID string `json:"project_id"`
	Path      string `json:"path"`
	NewSHA256 string `json:"new_sha256"`
	Restored  bool   `json:"restored"`
}

// DecisionRunInput invokes a decision evaluation with destination-bound secret checks.
type DecisionRunInput struct {
	Protocol     string          `json:"protocol,omitempty"`
	Endpoint     string          `json:"endpoint,omitempty"`
	APIKeySecret string          `json:"api_key_secret,omitempty"`
	Payload      json.RawMessage `json:"payload"`
}

// DecisionRunResult returns a decision evaluation output.
type DecisionRunResult struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

// ObservabilitySnapshot summarizes redacted operational metrics.
type ObservabilitySnapshot struct {
	ActiveDBGeneration string `json:"active_db_generation"`
	AgentCount         int    `json:"agent_count"`
	ProjectCount       int    `json:"project_count"`
	WorkflowCount      int    `json:"workflow_count"`
	PulseTaskCount     int    `json:"pulse_task_count"`
}

// ComputerUseRuntimeState is a read-only external view of computer-use preferences.
// Enabling computer use remains strictly desktop-only.
type ComputerUseRuntimeState struct {
	Enabled         bool   `json:"enabled"`
	Foreground      bool   `json:"foreground"`
	VirtualDisplay  bool   `json:"virtual_display"`
	AllowSelf       bool   `json:"allow_self"`
	DecisionsFirst  bool   `json:"decisions_first"`
	RestartRequired bool   `json:"restart_required"`
	DesktopOnlyNote string `json:"desktop_only_note"`
}

// ExtendedDependencies plugs optional M3-M7 adapters into control.Service.
type ExtendedDependencies struct {
	Runs          RunManager
	Sessions      SessionReader
	Teams         TeamManager
	Workflows     WorkflowManager
	Pulse         PulseManager
	Memory        MemoryManager
	ProjectFiles  ProjectFileManager
	Settings      ExtendedSettingsManager
	AgentMutator  AgentMutator
	Secrets       SecretManager
	MCPServers    MCPServerManager
	Decisions     DecisionRunner
	Observability ObservabilityReader
	ComputerUse   ComputerUseReader
	Relaunch      func(ctx context.Context) error
}

// RunManager executes and inspects constrained durable runs.
type RunManager interface {
	StartRun(ctx context.Context, grant ExecutionGrant, in StartRunInput) (RunSummary, error)
	GetRun(ctx context.Context, runID string) (RunSummary, error)
	ListRunEvents(ctx context.Context, runID string, afterSeq int64, limit int) (RunEventPage, error)
	CancelRun(ctx context.Context, runID string) error
	AnswerClarification(ctx context.Context, runID, requestID, answer string, choiceIDs []string) error
}

// SessionReader reads externally owned session history.
type SessionReader interface {
	ListSessions(ctx context.Context, sessionIDs []string) ([]SessionSummary, error)
	GetMessages(ctx context.Context, sessionID string, limit int) ([]SessionMessage, error)
}

// TeamManager manages agent teams.
type TeamManager interface {
	ListTeams(ctx context.Context) ([]TeamSummary, error)
	UpsertTeam(ctx context.Context, in TeamUpsertInput) (TeamSummary, error)
	DeleteTeam(ctx context.Context, name string) error
}

// WorkflowManager manages and runs WARPP workflows.
type WorkflowManager interface {
	ListWorkflows(ctx context.Context) ([]WorkflowSummary, error)
	UpsertWorkflow(ctx context.Context, in WorkflowUpsertInput) (WorkflowSummary, error)
	DeleteWorkflow(ctx context.Context, id string) error
	RunWorkflow(ctx context.Context, grant ExecutionGrant, in RunWorkflowInput) (RunSummary, error)
}

// PulseManager manages scheduled Pulse tasks.
type PulseManager interface {
	ListTasks(ctx context.Context) ([]PulseTaskSummary, error)
	UpsertTask(ctx context.Context, in PulseTaskUpsertInput) (PulseTaskSummary, error)
	DeleteTask(ctx context.Context, id string) error
	TriggerTask(ctx context.Context, id string) (RunSummary, error)
}

// MemoryManager queries and manages beliefs/memory.
type MemoryManager interface {
	SearchBeliefs(ctx context.Context, query string, limit int) ([]BeliefSummary, error)
	UpsertBelief(ctx context.Context, key, content string) (BeliefSummary, error)
	DeleteBelief(ctx context.Context, id string) error
}

// ProjectFileManager reads authorized project files and performs guarded undo / approved mounts.
type ProjectFileManager interface {
	ListTree(ctx context.Context, projectID, path string) ([]ProjectFileEntry, error)
	ReadFile(ctx context.Context, projectID, path string) (ProjectFileContent, error)
	MountProject(ctx context.Context, name, rootPath string) (ProjectSummary, error)
	UndoFileChange(ctx context.Context, in FileUndoInput) (FileUndoResult, error)
}

// ExtendedSettingsManager handles logging, execution, prompts, additional domains, and rollback.
type ExtendedSettingsManager interface {
	GetLogging(ctx context.Context) (LoggingState, error)
	UpdateLogging(ctx context.Context, expectedRevision uint64, level string) (LoggingState, error)
	GetExecution(ctx context.Context) (ExecutionSettingsState, error)
	UpdateExecution(ctx context.Context, in ExecutionSettingsUpdateInput) (ExecutionSettingsState, error)
	GetPrompts(ctx context.Context) (PromptsState, error)
	UpdatePrompts(ctx context.Context, in PromptsUpdateInput) (PromptsState, error)
	PreviewPrompt(ctx context.Context, agentName string) (string, error)
	GetDomainSettings(ctx context.Context, domain string) (DomainSettingsState, error)
	RollbackSettings(ctx context.Context, expectedRevision uint64) (DomainSettingsState, error)
}

// AgentMutator performs approved agent mutations.
type AgentMutator interface {
	UpsertAgent(ctx context.Context, in AgentUpsertInput) (AgentDetail, error)
	DeleteAgent(ctx context.Context, name string) error
}

// SecretManager manages named secrets (strictly write-only for values).
type SecretManager interface {
	ListSecrets(ctx context.Context) ([]SecretMetadata, error)
	UpsertSecret(ctx context.Context, in SecretUpsertInput) (SecretMetadata, error)
	DeleteSecret(ctx context.Context, name string) error
}

// MCPServerManager manages upstream MCP servers (separate from pure schema validation).
type MCPServerManager interface {
	ListServers(ctx context.Context) ([]MCPServerMetadata, error)
	UpsertServer(ctx context.Context, in MCPServerUpsertInput) (MCPServerMetadata, error)
	DeleteServer(ctx context.Context, name string) error
}

// DecisionRunner executes decision endpoints with destination-bound secret checks.
type DecisionRunner interface {
	Defaults(ctx context.Context) (map[string]any, error)
	RunDecision(ctx context.Context, in DecisionRunInput) (DecisionRunResult, error)
}

// ObservabilityReader reports redacted operational metrics.
type ObservabilityReader interface {
	Snapshot(ctx context.Context) (ObservabilitySnapshot, error)
}

// ComputerUseReader reports read-only computer-use runtime state.
type ComputerUseReader interface {
	State(ctx context.Context) (ComputerUseRuntimeState, error)
}
