package persistence

import (
	"context"
	"time"
)

// Agent represents a stored agent configuration for CRUD.
type Agent struct {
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
	// for this agent. Zero means use the global fallback.
	SummaryContextWindowTokens int   `json:"summaryContextWindowTokens"`
	EnableTools                bool  `json:"enableTools"`
	RequestInfoEnabled         *bool `json:"requestInfoEnabled,omitempty"`
	// DesktopControl lets this agent use other apps on the computer when it is
	// asked in a local chat. Computer use must also be on for the whole app.
	DesktopControl  bool              `json:"desktopControl"`
	ImageGeneration bool              `json:"imageGeneration"`
	VideoGeneration bool              `json:"videoGeneration"`
	AutoDiscover    *bool             `json:"autoDiscover,omitempty"`
	Paused          bool              `json:"paused"`
	AllowTools      []string          `json:"allowTools"`
	ReasoningEffort string            `json:"reasoningEffort"`
	System          string            `json:"system"`
	PromptID        string            `json:"promptId,omitempty"`
	PromptVersionID string            `json:"promptVersionId,omitempty"`
	ExtraHeaders    map[string]string `json:"extraHeaders"`
	ExtraParams     map[string]any    `json:"extraParams"`
	Teams           []string          `json:"teams,omitempty"`
	Harness         *AgentHarness     `json:"harness,omitempty"`
	// CredentialsUnavailable is true only on display-safe responses when
	// persisted credentials cannot be decrypted with the active key.
	CredentialsUnavailable bool `json:"credentialsUnavailable,omitempty"`
}

// AgentHarness stores per-agent Forge harness overrides.
type AgentHarness struct {
	Enabled           bool                                  `json:"enabled"`
	Mode              string                                `json:"mode"`
	RescueEnabled     bool                                  `json:"rescueEnabled"`
	MaxRetriesPerStep int                                   `json:"maxRetriesPerStep"`
	MaxToolErrors     int                                   `json:"maxToolErrors"`
	TerminalTools     []string                              `json:"terminalTools"`
	RequiredSteps     []string                              `json:"requiredSteps"`
	ToolPrerequisites map[string][]AgentHarnessPrerequisite `json:"toolPrerequisites"`
	Compact           AgentHarnessCompact                   `json:"compact"`
}

// AgentHarnessPrerequisite requires one successful tool call before another tool can run.
type AgentHarnessPrerequisite struct {
	Tool     string `json:"tool"`
	MatchArg string `json:"matchArg"`
}

// AgentHarnessCompact stores per-agent harness compaction overrides.
type AgentHarnessCompact struct {
	Enabled         bool      `json:"enabled"`
	KeepRecentSteps int       `json:"keepRecentSteps"`
	PhaseThresholds []float64 `json:"phaseThresholds"`
}

// AgentTeam represents a team of agents with one member selected as orchestrator.
type AgentTeam struct {
	ID               int64     `json:"id"`
	UserID           int64     `json:"userId"`
	Name             string    `json:"name"`
	Description      string    `json:"description"`
	OrchestratorName string    `json:"orchestratorName"`
	Orchestrator     Agent     `json:"orchestrator"`
	Members          []string  `json:"members"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// AgentsStore defines CRUD over agents.
type AgentsStore interface {
	// SetPaused updates one existing row. A stale id or missing name returns false.
	SetPaused(ctx context.Context, userID int64, name string, id int64, paused bool) (bool, error)
	Init(ctx context.Context) error
	List(ctx context.Context, userID int64) ([]Agent, error)
	ListForDisplay(ctx context.Context, userID int64) ([]Agent, error)
	GetByName(ctx context.Context, userID int64, name string) (Agent, bool, error)
	GetForDisplay(ctx context.Context, userID int64, name string) (Agent, bool, error)
	Upsert(ctx context.Context, userID int64, s Agent) (Agent, error)
	Delete(ctx context.Context, userID int64, name string) error
}

// AgentTeamsStore defines CRUD over agent teams and memberships.
type AgentTeamsStore interface {
	Init(ctx context.Context) error
	List(ctx context.Context, userID int64) ([]AgentTeam, error)
	GetByName(ctx context.Context, userID int64, name string) (AgentTeam, bool, error)
	Upsert(ctx context.Context, userID int64, g AgentTeam) (AgentTeam, error)
	Delete(ctx context.Context, userID int64, name string) error
	AddMember(ctx context.Context, userID int64, teamName string, agentName string) error
	RemoveMember(ctx context.Context, userID int64, teamName string, agentName string) error
	ListMemberships(ctx context.Context, userID int64) (map[string][]string, error)
}
