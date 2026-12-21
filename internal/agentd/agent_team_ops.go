package agentd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"manifold/internal/agents"
	"manifold/internal/defaultprompt"
	"manifold/internal/observability"
	persist "manifold/internal/persistence"
	"manifold/internal/tools"
)

var errOrchestratorDelete = errors.New("cannot delete orchestrator")
var errTeamOrchestratorInUse = errors.New("cannot remove team orchestrator")

func (a *app) listAgentsForUser(ctx context.Context, userID int64) ([]persist.Agent, error) {
	list, err := a.specStore.ListForDisplay(ctx, userID)
	if err != nil {
		return nil, err
	}

	membership := a.teamMembershipsForUser(ctx, userID)
	out := make([]persist.Agent, 0, len(list)+1)
	orchestrator := a.orchestratorAgent(ctx, userID)
	orchestrator.Teams = membership[orchestrator.Name]
	out = append(out, orchestrator)
	out = append(out, list...)
	for i := range out {
		if teams, ok := membership[out[i].Name]; ok {
			out[i].Teams = teams
		}
	}
	for i := range out {
		out[i] = a.agentForResponse(out[i])
	}
	return out, nil
}

func (a *app) getAgentForUser(ctx context.Context, userID int64, name string) (persist.Agent, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return persist.Agent{}, false, nil
	}
	if name == agents.OrchestratorName {
		sp := a.orchestratorAgent(ctx, userID)
		sp.Teams = a.teamMembershipsForUser(ctx, userID)[sp.Name]
		return a.agentForResponse(sp), true, nil
	}
	sp, ok, err := a.specStore.GetForDisplay(ctx, userID, name)
	if err != nil || !ok {
		return sp, ok, err
	}
	sp.Teams = a.teamMembershipsForUser(ctx, userID)[sp.Name]
	return a.agentForResponse(sp), true, nil
}

func (a *app) agentForResponse(sp persist.Agent) persist.Agent {
	if sp.APIKey != "" || strings.TrimSpace(sp.APIKeySecret) != "" {
		sp.APIKey = observability.RedactedValue
	}
	sp.ExtraHeaders = redactAgentHeaders(sp.ExtraHeaders)
	if redacted, ok := observability.RedactValue(sp.ExtraParams).(map[string]any); ok {
		sp.ExtraParams = redacted
	}
	sp.AllowTools = canonicalToolNames(a.baseToolRegistry, sp.AllowTools)
	return sp
}

// canonicalToolNames replaces legacy aliases in a saved allow-list. The editor
// matches entries against current tool names, so an alias left in place could
// not be seen or unchecked there. Names no tool claims are kept: their MCP
// server may only be offline.
func canonicalToolNames(reg tools.Registry, names []string) []string {
	if len(names) == 0 {
		return names
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if name = tools.ResolveToolName(reg, name); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func redactAgentHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return headers
	}
	redacted, ok := observability.RedactValue(headers).(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(redacted))
	for key, value := range redacted {
		if text, ok := value.(string); ok {
			out[key] = text
		}
	}
	return out
}

func (a *app) createAgentForUser(ctx context.Context, userID int64, sp persist.Agent) (persist.Agent, int, error) {
	name := strings.TrimSpace(sp.Name)
	if name == "" {
		return persist.Agent{}, 0, errors.New("name required")
	}
	sp = a.prepareAgentInput(sp)
	defaultPromptID, defaultVersionID, err := a.defaultPromptReference(ctx, userID)
	if err != nil {
		return persist.Agent{}, 0, fmt.Errorf("resolve default prompt: %w", err)
	}
	if strings.TrimSpace(sp.PromptID) == "" && strings.TrimSpace(sp.PromptVersionID) == "" {
		sp.PromptID, sp.PromptVersionID = defaultPromptID, defaultVersionID
	}
	if strings.TrimSpace(sp.System) == "" && sp.PromptID == defaultPromptID && sp.PromptVersionID == defaultVersionID {
		sp.System = defaultprompt.Content
	}
	if name == agents.OrchestratorName {
		if userID == systemUserID {
			if err := a.applyOrchestratorUpdate(ctx, sp); err != nil {
				return persist.Agent{}, 0, err
			}
			updated, _, _ := a.getAgentForUser(ctx, userID, agents.OrchestratorName)
			return updated, 200, nil
		}
		updated, err := a.saveUserOrchestratorOverlay(ctx, userID, sp)
		return updated, httpStatusCreated, err
	}
	saved, err := a.saveAgentForUser(ctx, userID, name, sp)
	return a.agentForResponse(saved), httpStatusCreated, err
}

func (a *app) updateAgentForUser(ctx context.Context, userID int64, name string, sp persist.Agent) (persist.Agent, error) {
	sp = a.prepareAgentInput(sp)
	if name == agents.OrchestratorName {
		if userID == systemUserID {
			if err := a.applyOrchestratorUpdate(ctx, sp); err != nil {
				return persist.Agent{}, err
			}
			updated, _, _ := a.getAgentForUser(ctx, userID, agents.OrchestratorName)
			return updated, nil
		}
		return a.saveUserOrchestratorOverlay(ctx, userID, sp)
	}
	saved, err := a.saveAgentForUser(ctx, userID, name, sp)
	return a.agentForResponse(saved), err
}

func (a *app) deleteAgentForUser(ctx context.Context, userID int64, name string) error {
	if name == agents.OrchestratorName {
		return errOrchestratorDelete
	}
	if err := a.ensureAgentNotTeamOrchestrator(ctx, userID, name); err != nil {
		return err
	}
	if err := a.specStore.Delete(ctx, userID, name); err != nil {
		return err
	}
	if err := a.removeAgentFromTeams(ctx, userID, name); err != nil {
		return err
	}
	a.invalidateAgentsCache(ctx)
	return nil
}

func (a *app) saveAgentForUser(ctx context.Context, userID int64, name string, sp persist.Agent) (persist.Agent, error) {
	sp.Name = name
	sp.UserID = userID
	saved, err := a.specStore.Upsert(ctx, userID, sp)
	if err != nil {
		return persist.Agent{}, err
	}
	if err := a.applyTeamMemberships(ctx, userID, saved.Name, sp.Teams); err != nil {
		return persist.Agent{}, err
	}
	saved.Teams = sp.Teams
	a.invalidateAgentsCache(ctx)
	return a.agentForResponse(saved), nil
}

func (a *app) saveUserOrchestratorOverlay(ctx context.Context, userID int64, sp persist.Agent) (persist.Agent, error) {
	sp.Name = agents.OrchestratorName
	sp.UserID = userID
	if _, err := a.specStore.Upsert(ctx, userID, sp); err != nil {
		return persist.Agent{}, err
	}
	a.invalidateAgentsCache(ctx)
	updated, _, _ := a.getAgentForUser(ctx, userID, agents.OrchestratorName)
	return updated, nil
}

func (a *app) prepareAgentInput(sp persist.Agent) persist.Agent {
	if strings.TrimSpace(sp.Provider) == "" {
		sp.Provider = a.cfg.LLMClient.Provider
	}
	return sp
}

func (a *app) listTeamsForUser(ctx context.Context, userID int64) ([]persist.AgentTeam, error) {
	return a.teamStore.List(ctx, userID)
}

func (a *app) getTeamForUser(ctx context.Context, userID int64, name string) (persist.AgentTeam, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return persist.AgentTeam{}, false, nil
	}
	return a.teamStore.GetByName(ctx, userID, name)
}

func (a *app) createTeamForUser(ctx context.Context, userID int64, team persist.AgentTeam) (persist.AgentTeam, error) {
	team.Name = strings.TrimSpace(team.Name)
	if team.Name == "" {
		return persist.AgentTeam{}, errors.New("name required")
	}
	team.UserID = userID
	team.OrchestratorName = strings.TrimSpace(team.OrchestratorName)
	if _, _, err := a.resolveTeamOrchestratorAgent(ctx, userID, team); err != nil {
		return persist.AgentTeam{}, err
	}
	return a.teamStore.Upsert(ctx, userID, team)
}

func (a *app) updateTeamForUser(ctx context.Context, userID int64, name string, team persist.AgentTeam) (persist.AgentTeam, error) {
	team.Name = strings.TrimSpace(name)
	team.UserID = userID
	team.OrchestratorName = strings.TrimSpace(team.OrchestratorName)
	if _, _, err := a.resolveTeamOrchestratorAgent(ctx, userID, team); err != nil {
		return persist.AgentTeam{}, err
	}
	return a.teamStore.Upsert(ctx, userID, team)
}

func (a *app) deleteTeamForUser(ctx context.Context, userID int64, name string) error {
	return a.teamStore.Delete(ctx, userID, name)
}

func (a *app) addAgentToTeamForUser(ctx context.Context, userID int64, teamName, agentName string) error {
	return a.teamStore.AddMember(ctx, userID, teamName, agentName)
}

func (a *app) removeAgentFromTeamForUser(ctx context.Context, userID int64, teamName, agentName string) error {
	if a.teamStore == nil {
		return nil
	}
	team, ok, err := a.teamStore.GetByName(ctx, userID, teamName)
	if err != nil {
		return err
	}
	if ok && strings.EqualFold(strings.TrimSpace(team.OrchestratorName), strings.TrimSpace(agentName)) {
		return errTeamOrchestratorInUse
	}
	return a.teamStore.RemoveMember(ctx, userID, teamName, agentName)
}

func (a *app) resolveTeamOrchestratorAgent(ctx context.Context, userID int64, team persist.AgentTeam) (persist.Agent, int, error) {
	name := strings.TrimSpace(team.OrchestratorName)
	if name == "" {
		return persist.Agent{}, httpStatusBadRequest, errors.New("team orchestrator is required")
	}
	if strings.EqualFold(name, agents.OrchestratorName) {
		return persist.Agent{}, httpStatusBadRequest, errors.New("team orchestrator must be a persisted agent, not the reserved orchestrator")
	}
	if !teamHasMember(team.Members, name) {
		return persist.Agent{}, httpStatusBadRequest, errors.New("team orchestrator must be a team member")
	}
	if a.specStore == nil {
		return persist.Agent{}, httpStatusInternalServerError, errors.New("agents unavailable")
	}
	sp, ok, err := a.specStore.GetByName(ctx, userID, name)
	if err != nil {
		return persist.Agent{}, httpStatusInternalServerError, fmt.Errorf("failed to load team orchestrator agent: %w", err)
	}
	if !ok {
		return persist.Agent{}, httpStatusBadRequest, fmt.Errorf("team orchestrator agent not found: %s", name)
	}
	if sp.Paused {
		return persist.Agent{}, httpStatusBadRequest, fmt.Errorf("team orchestrator agent is paused: %s", name)
	}
	return a.resolveAgentAPIKey(ctx, userID, sp), 0, nil
}

func (a *app) ensureAgentNotTeamOrchestrator(ctx context.Context, userID int64, agentName string) error {
	if a.teamStore == nil {
		return nil
	}
	teams, err := a.teamStore.List(ctx, userID)
	if err != nil {
		return err
	}
	for _, team := range teams {
		if strings.EqualFold(strings.TrimSpace(team.OrchestratorName), strings.TrimSpace(agentName)) {
			return errTeamOrchestratorInUse
		}
	}
	return nil
}

func teamHasMember(members []string, name string) bool {
	name = strings.TrimSpace(name)
	for _, member := range members {
		if strings.EqualFold(strings.TrimSpace(member), name) {
			return true
		}
	}
	return false
}

const httpStatusCreated = 201
const httpStatusBadRequest = 400
const httpStatusInternalServerError = 500

func (a *app) setAgentPaused(ctx context.Context, userID int64, name string, id int64, paused bool) (bool, error) {
	if strings.EqualFold(name, agents.OrchestratorName) {
		return false, nil
	}
	updated, err := a.specStore.SetPaused(ctx, userID, name, id, paused)
	if err == nil && updated {
		a.invalidateAgentsCache(ctx)
	}
	return updated, err
}
