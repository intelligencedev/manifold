package databases

import (
	"manifold/internal/config"
	"manifold/internal/persistence"
)

// The in-memory stores back the "memory" database backend, which tests and
// ephemeral runs use. They keep nothing after the process exits.

// NewMemoryCommandPolicyStore returns an in-memory command policy store.
func NewMemoryCommandPolicyStore() persistence.CommandPolicyStore {
	return &memCommandPolicyStore{
		m:                map[int64]map[string]config.ExecCommandRule{},
		sessionOverrides: map[int64]map[string]persistence.CommandPolicySessionOverride{},
	}
}

// NewMemoryNamedSecretsStore returns an in-memory named secrets store.
func NewMemoryNamedSecretsStore() persistence.NamedSecretsStore {
	return &memNamedSecretsStore{m: map[int64]map[string]memNamedSecret{}}
}

// NewMemoryMCPStore returns an in-memory MCP server store.
func NewMemoryMCPStore() persistence.MCPStore {
	return &memMCPStore{m: map[int64]map[string]persistence.MCPServer{}}
}

// NewMemorySpecialistTeamsStore returns an in-memory specialist teams store.
func NewMemorySpecialistTeamsStore() persistence.SpecialistTeamsStore {
	return &memTeamStore{teams: map[int64]map[string]persistence.SpecialistTeam{}, memberships: map[int64]map[string]map[string]struct{}{}}
}

// NewMemorySpecialistsStore returns an in-memory specialists store.
func NewMemorySpecialistsStore() persistence.SpecialistsStore {
	return &memSpecStore{m: map[int64]map[string]persistence.Specialist{}}
}

// NewMemoryUserPreferencesStore returns an in-memory user preferences store.
func NewMemoryUserPreferencesStore() persistence.UserPreferencesStore {
	return &memUserPreferencesStore{m: map[int64]persistence.UserPreferences{}}
}

// NewMemoryPulseStore returns an in-memory pulse store.
func NewMemoryPulseStore() persistence.PulseStore {
	return &memPulseStore{
		rooms: map[string]persistence.PulseRoom{},
		tasks: map[string]map[string]persistence.PulseTask{},
	}
}

// NewMemoryProjectsStore returns an in-memory projects store.
func NewMemoryProjectsStore() persistence.ProjectsStore {
	return newMemoryProjectsStore()
}

// NewMemoryWarppStore returns an in-memory WARPP workflow store.
func NewMemoryWarppStore() persistence.WarppWorkflowStore {
	return &memWarppStore{records: map[int64]map[string]persistence.WarppWorkflowRecord{}}
}
