package control

import (
	"time"

	"manifold/internal/observability"
)

// Status describes operational health for external callers.
type Status struct {
	Status             string `json:"status"`
	Version            string `json:"version"`
	Ready              bool   `json:"ready"`
	ActiveDBGeneration string `json:"active_db_generation"`
}

// AgentSummary is a safe external projection of an agent definition.
// It intentionally excludes credentials, headers, and raw system prompts.
type AgentSummary struct {
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Model          string `json:"model,omitempty"`
	Paused         bool   `json:"paused"`
	EnableTools    bool   `json:"enable_tools"`
	DesktopControl bool   `json:"desktop_control"`
}

// AgentDetail is a safe external detail projection of one agent.
type AgentDetail struct {
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	Provider       string   `json:"provider,omitempty"`
	Model          string   `json:"model,omitempty"`
	Paused         bool     `json:"paused"`
	EnableTools    bool     `json:"enable_tools"`
	AllowTools     []string `json:"allow_tools,omitempty"`
	DesktopControl bool     `json:"desktop_control"`
}

// ProjectSummary is a safe external projection of a project.
// Absolute host filesystem paths (rootPath) are intentionally omitted.
type ProjectSummary struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Mounted   bool      `json:"mounted"`
	UpdatedAt time.Time `json:"updated_at"`
}

// PricingCommitStatus describes the lifecycle outcome of a settings mutation.
type PricingCommitStatus string

const (
	CommitStatusValidated        PricingCommitStatus = "validated"
	CommitStatusCommitted        PricingCommitStatus = "committed"
	CommitStatusRevisionConflict PricingCommitStatus = "revision_conflict"
	CommitStatusRejected         PricingCommitStatus = "rejected"
)

// PricingState is the revisioned pricing configuration response.
type PricingState struct {
	Domain          string                    `json:"domain"`
	Revision        uint64                    `json:"revision"`
	Active          []observability.PriceRule `json:"active"`
	Saved           []observability.PriceRule `json:"saved"`
	RestartRequired bool                      `json:"restart_required"`
	RestartFields   []string                  `json:"restart_fields"`
	CommitStatus    PricingCommitStatus       `json:"commit_status"`
}

// PricingValidationInput is the typed payload for pure pricing validation.
type PricingValidationInput struct {
	Rules []observability.PriceRule `json:"rules"`
}

// PricingValidationResult describes whether candidate pricing rules compile.
type PricingValidationResult struct {
	Valid     bool   `json:"valid"`
	RuleCount int    `json:"rule_count"`
	Error     string `json:"error,omitempty"`
}

// PricingUpdateInput is the typed payload for updating pricing rules.
type PricingUpdateInput struct {
	ExpectedRevision uint64                    `json:"expected_revision"`
	Rules            []observability.PriceRule `json:"rules"`
	IdempotencyKey   string                    `json:"idempotency_key"`
}
