package persistence

import (
	"context"
	"time"
)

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
	// SetPaused updates one existing row. A stale id or missing name returns false.
	SetPaused(ctx context.Context, userID int64, name string, id int64, paused bool) (bool, error)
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
