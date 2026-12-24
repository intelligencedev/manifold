package externalaccess

import (
	"slices"
	"strings"
)

// Permission identifies one granular external capability.
type Permission string

const (
	PermStatusRead        Permission = "status:read"
	PermAgentsRead        Permission = "agents:read"
	PermAgentsWrite       Permission = "agents:write"
	PermTeamsRead         Permission = "teams:read"
	PermTeamsWrite        Permission = "teams:write"
	PermProjectsRead      Permission = "projects:read"
	PermProjectsMount     Permission = "projects:mount"
	PermFilesRead         Permission = "files:read"
	PermFilesWrite        Permission = "files:write"
	PermRunsCreate        Permission = "runs:create"
	PermRunsRead          Permission = "runs:read"
	PermRunsCancel        Permission = "runs:cancel"
	PermSessionsRead      Permission = "sessions:read"
	PermSessionsWrite     Permission = "sessions:write"
	PermWorkflowsRead     Permission = "workflows:read"
	PermWorkflowsRun      Permission = "workflows:run"
	PermWorkflowsWrite    Permission = "workflows:write"
	PermPulseRead         Permission = "pulse:read"
	PermPulseWrite        Permission = "pulse:write"
	PermMemoryRead        Permission = "memory:read"
	PermMemoryWrite       Permission = "memory:write"
	PermPricingRead       Permission = "pricing:read"
	PermPricingWrite      Permission = "pricing:write"
	PermLoggingRead       Permission = "logging:read"
	PermLoggingWrite      Permission = "logging:write"
	PermExecutionRead     Permission = "execution:read"
	PermExecutionWrite    Permission = "execution:write"
	PermPromptsRead       Permission = "prompts:read"
	PermPromptsWrite      Permission = "prompts:write"
	PermSettingsRead      Permission = "settings:read"
	PermSettingsWrite     Permission = "settings:write"
	PermSecretsReadMeta   Permission = "secrets:read_meta"
	PermSecretsWrite      Permission = "secrets:write"
	PermSecretsBind       Permission = "secrets:bind"
	PermMCPRead           Permission = "mcp:read"
	PermMCPManage         Permission = "mcp:manage"
	PermDecisionsRead     Permission = "decisions:read"
	PermDecisionsRun      Permission = "decisions:run"
	PermObservabilityRead Permission = "observability:read"
	PermComputerUseRead   Permission = "computer_use:read"
	PermRelaunchRequest   Permission = "relaunch:request"
)

// Preset identifies a user-facing permission bundle in Settings.
type Preset string

const (
	PresetObserver             Preset = "observer"
	PresetAgentRunner          Preset = "agent_runner"
	PresetProjectAutomation    Preset = "project_automation"
	PresetConfigurationManager Preset = "configuration_manager"
	PresetFullAutomation       Preset = "full_automation"
	PresetCustom               Preset = "custom"
)

var allSupportedPermissions = []Permission{
	PermStatusRead,
	PermAgentsRead,
	PermAgentsWrite,
	PermTeamsRead,
	PermTeamsWrite,
	PermProjectsRead,
	PermProjectsMount,
	PermFilesRead,
	PermFilesWrite,
	PermRunsCreate,
	PermRunsRead,
	PermRunsCancel,
	PermSessionsRead,
	PermSessionsWrite,
	PermWorkflowsRead,
	PermWorkflowsRun,
	PermWorkflowsWrite,
	PermPulseRead,
	PermPulseWrite,
	PermMemoryRead,
	PermMemoryWrite,
	PermPricingRead,
	PermPricingWrite,
	PermLoggingRead,
	PermLoggingWrite,
	PermExecutionRead,
	PermExecutionWrite,
	PermPromptsRead,
	PermPromptsWrite,
	PermSettingsRead,
	PermSettingsWrite,
	PermSecretsReadMeta,
	PermSecretsWrite,
	PermSecretsBind,
	PermMCPRead,
	PermMCPManage,
	PermDecisionsRead,
	PermDecisionsRun,
	PermObservabilityRead,
	PermComputerUseRead,
	PermRelaunchRequest,
}

// SupportedPermissions returns the full granular permission catalog.
func SupportedPermissions() []Permission {
	out := slices.Clone(allSupportedPermissions)
	slices.Sort(out)
	return out
}

// PermissionsForPreset resolves a preset into canonical sorted permissions.
func PermissionsForPreset(preset Preset) ([]Permission, bool) {
	var perms []Permission
	switch preset {
	case PresetObserver:
		perms = []Permission{
			PermStatusRead,
			PermAgentsRead,
			PermTeamsRead,
			PermProjectsRead,
			PermWorkflowsRead,
			PermPulseRead,
			PermMemoryRead,
			PermPricingRead,
			PermLoggingRead,
			PermExecutionRead,
			PermPromptsRead,
			PermSettingsRead,
			PermSecretsReadMeta,
			PermMCPRead,
			PermDecisionsRead,
			PermObservabilityRead,
			PermComputerUseRead,
		}
	case PresetAgentRunner:
		obs, _ := PermissionsForPreset(PresetObserver)
		perms = append(obs,
			PermRunsCreate,
			PermRunsRead,
			PermRunsCancel,
			PermSessionsRead,
			PermWorkflowsRun,
			PermDecisionsRun,
		)
	case PresetProjectAutomation:
		runner, _ := PermissionsForPreset(PresetAgentRunner)
		perms = append(runner,
			PermFilesRead,
			PermFilesWrite,
			PermMemoryWrite,
			PermProjectsMount,
		)
	case PresetConfigurationManager:
		obs, _ := PermissionsForPreset(PresetObserver)
		perms = append(obs,
			PermPricingWrite,
			PermLoggingWrite,
			PermExecutionWrite,
			PermPromptsWrite,
			PermSettingsWrite,
			PermAgentsWrite,
			PermTeamsWrite,
			PermWorkflowsWrite,
			PermPulseWrite,
			PermMCPManage,
			PermSecretsWrite,
			PermSecretsBind,
		)
	case PresetFullAutomation:
		perms = slices.Clone(allSupportedPermissions)
	default:
		return nil, false
	}
	slices.Sort(perms)
	return slices.Compact(perms), true
}

// ValidatePermissions checks and deduplicates a permission list against known permissions.
func ValidatePermissions(perms []Permission) ([]Permission, bool) {
	if len(perms) == 0 {
		return nil, false
	}
	known := make(map[Permission]struct{}, len(allSupportedPermissions))
	for _, p := range allSupportedPermissions {
		known[p] = struct{}{}
	}
	seen := make(map[Permission]struct{}, len(perms))
	out := make([]Permission, 0, len(perms))
	for _, raw := range perms {
		p := Permission(strings.TrimSpace(string(raw)))
		if _, ok := known[p]; !ok {
			return nil, false
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	slices.Sort(out)
	return out, len(out) > 0
}

// ResourceGrants restricts which specific resources and budgets a principal may use.
type ResourceGrants struct {
	Agents             []string `json:"agents,omitempty"`
	Teams              []string `json:"teams,omitempty"`
	Projects           []string `json:"projects,omitempty"`
	Workflows          []string `json:"workflows,omitempty"`
	MaxConcurrentRuns  int      `json:"max_concurrent_runs,omitempty"`
	MaxSteps           int      `json:"max_steps,omitempty"`
	AllowDelegation    bool     `json:"allow_delegation,omitempty"`
	MaxDelegationDepth int      `json:"max_delegation_depth,omitempty"`
}

// EffectiveMaxConcurrentRuns returns the bounded concurrency limit for this principal.
func (g ResourceGrants) EffectiveMaxConcurrentRuns() int {
	if g.MaxConcurrentRuns > 0 && g.MaxConcurrentRuns <= 16 {
		return g.MaxConcurrentRuns
	}
	return 2
}

// EffectiveMaxSteps returns the step cap for externally initiated runs.
func (g ResourceGrants) EffectiveMaxSteps() int {
	if g.MaxSteps > 0 && g.MaxSteps <= 100 {
		return g.MaxSteps
	}
	return 25
}

// EffectiveMaxDelegationDepth returns the bounded delegation depth cap.
func (g ResourceGrants) EffectiveMaxDelegationDepth() int {
	if !g.AllowDelegation {
		return 0
	}
	if g.MaxDelegationDepth > 0 && g.MaxDelegationDepth <= 4 {
		return g.MaxDelegationDepth
	}
	return 2
}

// Principal represents an authenticated external caller and its delegated grant.
type Principal struct {
	ID            string         `json:"id"`
	Label         string         `json:"label"`
	Preset        Preset         `json:"preset"`
	Permissions   []Permission   `json:"permissions"`
	Grants        ResourceGrants `json:"grants"`
	GrantRevision uint64         `json:"grant_revision"`
}

// Has reports whether the principal holds perm.
func (p *Principal) Has(perm Permission) bool {
	if p == nil {
		return false
	}
	return slices.Contains(p.Permissions, perm)
}

// PermissionStrings returns the principal's permissions as plain strings.
func (p *Principal) PermissionStrings() []string {
	if p == nil {
		return nil
	}
	out := make([]string, len(p.Permissions))
	for i, perm := range p.Permissions {
		out[i] = string(perm)
	}
	return out
}
