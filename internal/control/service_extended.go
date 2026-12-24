package control

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"

	"manifold/internal/config"
)

// --- M3/M4: Execution, Sessions & Clarifications ---

// StartRun launches a constrained durable run after verifying target and project allowlists.
func (s *Service) StartRun(ctx context.Context, grant ExecutionGrant, in StartRunInput, allowedAgents, allowedTeams, allowedProjects []string) (RunSummary, error) {
	if s == nil || s.ext.Runs == nil {
		return RunSummary{}, NewError(CodeServiceUnavailable, "durable execution unavailable", nil)
	}
	in.TargetType = strings.ToLower(strings.TrimSpace(in.TargetType))
	if in.TargetType == "" {
		in.TargetType = "agent"
	}
	if in.TargetType != "agent" && in.TargetType != "team" {
		return RunSummary{}, NewError(CodeValidationFailed, "target_type must be 'agent' or 'team'", nil)
	}
	in.TargetName = strings.TrimSpace(in.TargetName)
	in.ProjectID = strings.TrimSpace(in.ProjectID)
	in.Prompt = strings.TrimSpace(in.Prompt)
	if in.TargetName == "" || in.ProjectID == "" || in.Prompt == "" {
		return RunSummary{}, NewError(CodeValidationFailed, "target_name, project_id, and prompt are required", nil)
	}
	if in.TargetType == "agent" && len(allowedAgents) > 0 {
		if _, ok := normalizeSet(allowedAgents)[strings.ToLower(in.TargetName)]; !ok {
			return RunSummary{}, NewError(CodePermissionDenied, "agent not authorized for this token", nil)
		}
	}
	if in.TargetType == "team" && len(allowedTeams) > 0 {
		if _, ok := normalizeSet(allowedTeams)[strings.ToLower(in.TargetName)]; !ok {
			return RunSummary{}, NewError(CodePermissionDenied, "team not authorized for this token", nil)
		}
	}
	if len(allowedProjects) > 0 {
		if _, ok := normalizeSet(allowedProjects)[strings.ToLower(in.ProjectID)]; !ok {
			return RunSummary{}, NewError(CodePermissionDenied, "project not authorized for this token", nil)
		}
	}
	res, err := s.ext.Runs.StartRun(ctx, grant, in)
	if err != nil {
		return RunSummary{}, AsError(err)
	}
	return res, nil
}

// GetRun returns the current state of an owned durable run.
func (s *Service) GetRun(ctx context.Context, runID string) (RunSummary, error) {
	if s == nil || s.ext.Runs == nil {
		return RunSummary{}, NewError(CodeServiceUnavailable, "durable execution unavailable", nil)
	}
	res, err := s.ext.Runs.GetRun(ctx, runID)
	if err != nil {
		return RunSummary{}, AsError(err)
	}
	return res, nil
}

// ListRunEvents returns paginated safe events for an owned durable run.
func (s *Service) ListRunEvents(ctx context.Context, runID string, afterSeq int64, limit int) (RunEventPage, error) {
	if s == nil || s.ext.Runs == nil {
		return RunEventPage{}, NewError(CodeServiceUnavailable, "durable execution unavailable", nil)
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	page, err := s.ext.Runs.ListRunEvents(ctx, runID, afterSeq, limit)
	if err != nil {
		return RunEventPage{}, AsError(err)
	}
	return page, nil
}

// CancelRun cancels an owned durable run.
func (s *Service) CancelRun(ctx context.Context, runID string) error {
	if s == nil || s.ext.Runs == nil {
		return NewError(CodeServiceUnavailable, "durable execution unavailable", nil)
	}
	if err := s.ext.Runs.CancelRun(ctx, runID); err != nil {
		return AsError(err)
	}
	return nil
}

// AnswerClarification delivers an answer to an already-verified clarification request.
func (s *Service) AnswerClarification(ctx context.Context, in ClarificationAnswerInput) error {
	if s == nil || s.ext.Runs == nil {
		return NewError(CodeServiceUnavailable, "durable execution unavailable", nil)
	}
	if err := s.ext.Runs.AnswerClarification(ctx, in.RunID, in.RequestID, in.Answer, in.ChoiceIDs); err != nil {
		return AsError(err)
	}
	return nil
}

// ListSessions lists externally owned sessions.
func (s *Service) ListSessions(ctx context.Context, sessionIDs []string) ([]SessionSummary, error) {
	if s == nil || s.ext.Sessions == nil {
		return []SessionSummary{}, nil
	}
	if len(sessionIDs) == 0 {
		return []SessionSummary{}, nil
	}
	list, err := s.ext.Sessions.ListSessions(ctx, sessionIDs)
	if err != nil {
		return nil, AsError(err)
	}
	return list, nil
}

// GetMessages returns paginated messages for an owned session.
func (s *Service) GetMessages(ctx context.Context, sessionID string, limit int) ([]SessionMessage, error) {
	if s == nil || s.ext.Sessions == nil {
		return nil, NewError(CodeServiceUnavailable, "session service unavailable", nil)
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	list, err := s.ext.Sessions.GetMessages(ctx, sessionID, limit)
	if err != nil {
		return nil, AsError(err)
	}
	return list, nil
}

// --- M5: Teams & Workflows ---

// ListTeams lists authorized agent teams.
func (s *Service) ListTeams(ctx context.Context, allowedTeams []string) ([]TeamSummary, error) {
	if s == nil || s.ext.Teams == nil {
		return []TeamSummary{}, nil
	}
	all, err := s.ext.Teams.ListTeams(ctx)
	if err != nil {
		return nil, AsError(err)
	}
	if len(allowedTeams) == 0 {
		return all, nil
	}
	allowed := normalizeSet(allowedTeams)
	out := make([]TeamSummary, 0, len(all))
	for _, tm := range all {
		if _, ok := allowed[strings.ToLower(tm.Name)]; ok {
			out = append(out, tm)
		}
	}
	return out, nil
}

// UpsertTeam creates or updates an agent team (after desktop approval).
func (s *Service) UpsertTeam(ctx context.Context, in TeamUpsertInput) (TeamSummary, error) {
	if s == nil || s.ext.Teams == nil {
		return TeamSummary{}, NewError(CodeServiceUnavailable, "team service unavailable", nil)
	}
	if strings.TrimSpace(in.Name) == "" {
		return TeamSummary{}, NewError(CodeValidationFailed, "team name is required", nil)
	}
	return s.ext.Teams.UpsertTeam(ctx, in)
}

// DeleteTeam deletes an agent team (after desktop approval).
func (s *Service) DeleteTeam(ctx context.Context, name string) error {
	if s == nil || s.ext.Teams == nil {
		return NewError(CodeServiceUnavailable, "team service unavailable", nil)
	}
	return s.ext.Teams.DeleteTeam(ctx, name)
}

// ListWorkflows lists authorized WARPP workflows.
func (s *Service) ListWorkflows(ctx context.Context, allowedWorkflows []string) ([]WorkflowSummary, error) {
	if s == nil || s.ext.Workflows == nil {
		return []WorkflowSummary{}, nil
	}
	all, err := s.ext.Workflows.ListWorkflows(ctx)
	if err != nil {
		return nil, AsError(err)
	}
	if len(allowedWorkflows) == 0 {
		return all, nil
	}
	allowed := normalizeSet(allowedWorkflows)
	out := make([]WorkflowSummary, 0, len(all))
	for _, wf := range all {
		if _, ok := allowed[strings.ToLower(wf.ID)]; ok {
			out = append(out, wf)
		}
	}
	return out, nil
}

// UpsertWorkflow creates or updates a WARPP workflow (after desktop approval).
func (s *Service) UpsertWorkflow(ctx context.Context, in WorkflowUpsertInput) (WorkflowSummary, error) {
	if s == nil || s.ext.Workflows == nil {
		return WorkflowSummary{}, NewError(CodeServiceUnavailable, "workflow service unavailable", nil)
	}
	return s.ext.Workflows.UpsertWorkflow(ctx, in)
}

// DeleteWorkflow deletes a WARPP workflow (after desktop approval).
func (s *Service) DeleteWorkflow(ctx context.Context, id string) error {
	if s == nil || s.ext.Workflows == nil {
		return NewError(CodeServiceUnavailable, "workflow service unavailable", nil)
	}
	return s.ext.Workflows.DeleteWorkflow(ctx, id)
}

// RunWorkflow executes an authorized WARPP workflow.
func (s *Service) RunWorkflow(ctx context.Context, grant ExecutionGrant, in RunWorkflowInput, allowedWorkflows []string) (RunSummary, error) {
	if s == nil || s.ext.Workflows == nil {
		return RunSummary{}, NewError(CodeServiceUnavailable, "workflow service unavailable", nil)
	}
	in.WorkflowID = strings.TrimSpace(in.WorkflowID)
	if in.WorkflowID == "" {
		return RunSummary{}, NewError(CodeValidationFailed, "workflow_id is required", nil)
	}
	if len(allowedWorkflows) > 0 {
		if _, ok := normalizeSet(allowedWorkflows)[strings.ToLower(in.WorkflowID)]; !ok {
			return RunSummary{}, NewError(CodePermissionDenied, "workflow not authorized for this token", nil)
		}
	}
	return s.ext.Workflows.RunWorkflow(ctx, grant, in)
}

// --- M6: Settings Parity, Agents CRUD, Pulse, Memory, Project Files ---

// GetLogging reads the revisioned global logging level.
func (s *Service) GetLogging(ctx context.Context) (LoggingState, error) {
	if s == nil || s.ext.Settings == nil {
		return LoggingState{}, NewError(CodeServiceUnavailable, "logging settings unavailable", nil)
	}
	return s.ext.Settings.GetLogging(ctx)
}

// UpdateLogging validates and updates the live global logging level.
func (s *Service) UpdateLogging(ctx context.Context, in LoggingUpdateInput) (LoggingState, error) {
	if s == nil || s.ext.Settings == nil {
		return LoggingState{}, NewError(CodeServiceUnavailable, "logging settings unavailable", nil)
	}
	switch strings.ToLower(strings.TrimSpace(in.Level)) {
	case "trace", "debug", "info", "warn", "error":
	default:
		return LoggingState{}, NewError(CodeValidationFailed, "level must be one of trace, debug, info, warn, error", nil)
	}
	return s.ext.Settings.UpdateLogging(ctx, in.ExpectedRevision, strings.ToLower(strings.TrimSpace(in.Level)))
}

// GetExecution reads the revisioned execution & sandbox preferences.
func (s *Service) GetExecution(ctx context.Context) (ExecutionSettingsState, error) {
	if s == nil || s.ext.Settings == nil {
		return ExecutionSettingsState{}, NewError(CodeServiceUnavailable, "execution settings unavailable", nil)
	}
	return s.ext.Settings.GetExecution(ctx)
}

// ValidateExecution validates candidate execution & sandbox settings with zero side effects.
func (s *Service) ValidateExecution(_ context.Context, in ExecutionSettingsUpdateInput) PricingValidationResult {
	mode, err := config.ParseSandboxMode(in.Sandbox)
	if err != nil || mode.String() != in.Sandbox || in.Sandbox == "" {
		return PricingValidationResult{Valid: false, Error: "sandbox must be enforced, permissive, or off"}
	}
	if in.MaxSteps < 0 {
		return PricingValidationResult{Valid: false, Error: "max_steps must be >= 0"}
	}
	if in.MaxToolParallelism != nil && *in.MaxToolParallelism < 0 {
		return PricingValidationResult{Valid: false, Error: "max_tool_parallelism must be >= 0"}
	}
	return PricingValidationResult{Valid: true}
}

// UpdateExecution commits validated execution preferences (approval-gated when weakening sandbox).
func (s *Service) UpdateExecution(ctx context.Context, in ExecutionSettingsUpdateInput) (ExecutionSettingsState, error) {
	if s == nil || s.ext.Settings == nil {
		return ExecutionSettingsState{}, NewError(CodeServiceUnavailable, "execution settings unavailable", nil)
	}
	if res := s.ValidateExecution(ctx, in); !res.Valid {
		return ExecutionSettingsState{}, NewError(CodeValidationFailed, res.Error, nil)
	}
	return s.ext.Settings.UpdateExecution(ctx, in)
}

// GetPrompts reads prompt override configuration.
func (s *Service) GetPrompts(ctx context.Context) (PromptsState, error) {
	if s == nil || s.ext.Settings == nil {
		return PromptsState{}, NewError(CodeServiceUnavailable, "prompt settings unavailable", nil)
	}
	return s.ext.Settings.GetPrompts(ctx)
}

// UpdatePrompts commits approved prompt overrides.
func (s *Service) UpdatePrompts(ctx context.Context, in PromptsUpdateInput) (PromptsState, error) {
	if s == nil || s.ext.Settings == nil {
		return PromptsState{}, NewError(CodeServiceUnavailable, "prompt settings unavailable", nil)
	}
	return s.ext.Settings.UpdatePrompts(ctx, in)
}

// PreviewPrompt returns the composed system prompt preview for an agent.
func (s *Service) PreviewPrompt(ctx context.Context, agentName string) (string, error) {
	if s == nil || s.ext.Settings == nil {
		return "", NewError(CodeServiceUnavailable, "prompt preview unavailable", nil)
	}
	return s.ext.Settings.PreviewPrompt(ctx, agentName)
}

// GetDomainSettings returns a safe redacted snapshot for connections, embeddings, browser, speech, or memory.
func (s *Service) GetDomainSettings(ctx context.Context, domain string) (DomainSettingsState, error) {
	if s == nil || s.ext.Settings == nil {
		return DomainSettingsState{}, NewError(CodeServiceUnavailable, "settings unavailable", nil)
	}
	switch domain {
	case "connections", "embeddings", "browser", "speech", "memory":
		return s.ext.Settings.GetDomainSettings(ctx, domain)
	default:
		return DomainSettingsState{}, NewError(CodeValidationFailed, "unsupported settings domain", nil)
	}
}

// RollbackSettings restores settings.previous.json as a new validated revision (after desktop approval).
func (s *Service) RollbackSettings(ctx context.Context, expectedRevision uint64) (DomainSettingsState, error) {
	if s == nil || s.ext.Settings == nil {
		return DomainSettingsState{}, NewError(CodeServiceUnavailable, "settings rollback unavailable", nil)
	}
	return s.ext.Settings.RollbackSettings(ctx, expectedRevision)
}

// UpsertAgent creates or updates an agent (after desktop approval).
func (s *Service) UpsertAgent(ctx context.Context, in AgentUpsertInput) (AgentDetail, error) {
	if s == nil || s.ext.AgentMutator == nil {
		return AgentDetail{}, NewError(CodeServiceUnavailable, "agent mutation unavailable", nil)
	}
	if strings.TrimSpace(in.Name) == "" {
		return AgentDetail{}, NewError(CodeValidationFailed, "agent name is required", nil)
	}
	return s.ext.AgentMutator.UpsertAgent(ctx, in)
}

// DeleteAgent deletes an agent (after desktop approval).
func (s *Service) DeleteAgent(ctx context.Context, name string) error {
	if s == nil || s.ext.AgentMutator == nil {
		return NewError(CodeServiceUnavailable, "agent mutation unavailable", nil)
	}
	return s.ext.AgentMutator.DeleteAgent(ctx, name)
}

// ListPulseTasks returns scheduled Pulse tasks.
func (s *Service) ListPulseTasks(ctx context.Context) ([]PulseTaskSummary, error) {
	if s == nil || s.ext.Pulse == nil {
		return []PulseTaskSummary{}, nil
	}
	return s.ext.Pulse.ListTasks(ctx)
}

// UpsertPulseTask creates or updates a Pulse schedule (after desktop approval).
func (s *Service) UpsertPulseTask(ctx context.Context, in PulseTaskUpsertInput) (PulseTaskSummary, error) {
	if s == nil || s.ext.Pulse == nil {
		return PulseTaskSummary{}, NewError(CodeServiceUnavailable, "pulse service unavailable", nil)
	}
	return s.ext.Pulse.UpsertTask(ctx, in)
}

// DeletePulseTask deletes a Pulse schedule (after desktop approval).
func (s *Service) DeletePulseTask(ctx context.Context, id string) error {
	if s == nil || s.ext.Pulse == nil {
		return NewError(CodeServiceUnavailable, "pulse service unavailable", nil)
	}
	return s.ext.Pulse.DeleteTask(ctx, id)
}

// TriggerPulseTask runs a Pulse schedule now.
func (s *Service) TriggerPulseTask(ctx context.Context, id string) (RunSummary, error) {
	if s == nil || s.ext.Pulse == nil {
		return RunSummary{}, NewError(CodeServiceUnavailable, "pulse service unavailable", nil)
	}
	return s.ext.Pulse.TriggerTask(ctx, id)
}

// SearchBeliefs searches memory/belief records.
func (s *Service) SearchBeliefs(ctx context.Context, query string, limit int) ([]BeliefSummary, error) {
	if s == nil || s.ext.Memory == nil {
		return []BeliefSummary{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return s.ext.Memory.SearchBeliefs(ctx, query, limit)
}

// UpsertBelief creates or updates a belief record.
func (s *Service) UpsertBelief(ctx context.Context, key, content string) (BeliefSummary, error) {
	if s == nil || s.ext.Memory == nil {
		return BeliefSummary{}, NewError(CodeServiceUnavailable, "memory service unavailable", nil)
	}
	return s.ext.Memory.UpsertBelief(ctx, key, content)
}

// DeleteBelief removes a belief record.
func (s *Service) DeleteBelief(ctx context.Context, id string) error {
	if s == nil || s.ext.Memory == nil {
		return NewError(CodeServiceUnavailable, "memory service unavailable", nil)
	}
	return s.ext.Memory.DeleteBelief(ctx, id)
}

// ListProjectTree lists files inside an authorized project without exposing host paths.
func (s *Service) ListProjectTree(ctx context.Context, projectID, relPath string, allowedProjects []string) ([]ProjectFileEntry, error) {
	if s == nil || s.ext.ProjectFiles == nil {
		return nil, NewError(CodeServiceUnavailable, "project files unavailable", nil)
	}
	if err := checkProjectAllowed(projectID, allowedProjects); err != nil {
		return nil, err
	}
	if err := validateRelativePath(relPath); err != nil {
		return nil, err
	}
	return s.ext.ProjectFiles.ListTree(ctx, projectID, relPath)
}

// ReadProjectFile reads a bounded UTF-8 file inside an authorized project.
func (s *Service) ReadProjectFile(ctx context.Context, projectID, relPath string, allowedProjects []string) (ProjectFileContent, error) {
	if s == nil || s.ext.ProjectFiles == nil {
		return ProjectFileContent{}, NewError(CodeServiceUnavailable, "project files unavailable", nil)
	}
	if err := checkProjectAllowed(projectID, allowedProjects); err != nil {
		return ProjectFileContent{}, err
	}
	if err := validateRelativePath(relPath); err != nil || strings.TrimSpace(relPath) == "" {
		return ProjectFileContent{}, NewError(CodeValidationFailed, "valid relative file path is required", nil)
	}
	return s.ext.ProjectFiles.ReadFile(ctx, projectID, relPath)
}

// MountProject mounts a host directory after explicit native/desktop approval.
func (s *Service) MountProject(ctx context.Context, name, rootPath string) (ProjectSummary, error) {
	if s == nil || s.ext.ProjectFiles == nil {
		return ProjectSummary{}, NewError(CodeServiceUnavailable, "project mount unavailable", nil)
	}
	if strings.TrimSpace(name) == "" || !filepath.IsAbs(strings.TrimSpace(rootPath)) {
		return ProjectSummary{}, NewError(CodeValidationFailed, "name and absolute root_path are required", nil)
	}
	return s.ext.ProjectFiles.MountProject(ctx, strings.TrimSpace(name), filepath.Clean(rootPath))
}

// UndoFileChange performs a backend guarded undo with atomic SHA-256 conflict detection.
func (s *Service) UndoFileChange(ctx context.Context, in FileUndoInput, allowedProjects []string) (FileUndoResult, error) {
	if s == nil || s.ext.ProjectFiles == nil {
		return FileUndoResult{}, NewError(CodeServiceUnavailable, "file undo unavailable", nil)
	}
	if err := checkProjectAllowed(in.ProjectID, allowedProjects); err != nil {
		return FileUndoResult{}, err
	}
	if err := validateRelativePath(in.Path); err != nil || strings.TrimSpace(in.Path) == "" {
		return FileUndoResult{}, NewError(CodeValidationFailed, "valid relative file path is required", nil)
	}
	if strings.TrimSpace(in.ExpectedSHA256) == "" {
		return FileUndoResult{}, NewError(CodeValidationFailed, "expected_sha256 is required for guarded undo", nil)
	}
	return s.ext.ProjectFiles.UndoFileChange(ctx, in)
}

// --- M7: Privileged Integrations ---

// ListSecrets returns named secret metadata ONLY (never plaintext values).
func (s *Service) ListSecrets(ctx context.Context) ([]SecretMetadata, error) {
	if s == nil || s.ext.Secrets == nil {
		return []SecretMetadata{}, nil
	}
	return s.ext.Secrets.ListSecrets(ctx)
}

// UpsertSecret creates or rotates a named secret (after desktop approval).
func (s *Service) UpsertSecret(ctx context.Context, in SecretUpsertInput) (SecretMetadata, error) {
	if s == nil || s.ext.Secrets == nil {
		return SecretMetadata{}, NewError(CodeServiceUnavailable, "secrets store unavailable", nil)
	}
	if strings.TrimSpace(in.Name) == "" {
		return SecretMetadata{}, NewError(CodeValidationFailed, "secret name is required", nil)
	}
	return s.ext.Secrets.UpsertSecret(ctx, in)
}

// DeleteSecret deletes a named secret (after desktop approval).
func (s *Service) DeleteSecret(ctx context.Context, name string) error {
	if s == nil || s.ext.Secrets == nil {
		return NewError(CodeServiceUnavailable, "secrets store unavailable", nil)
	}
	return s.ext.Secrets.DeleteSecret(ctx, name)
}

// ListMCPServers lists redacted upstream MCP server metadata.
func (s *Service) ListMCPServers(ctx context.Context) ([]MCPServerMetadata, error) {
	if s == nil || s.ext.MCPServers == nil {
		return []MCPServerMetadata{}, nil
	}
	return s.ext.MCPServers.ListServers(ctx)
}

// ValidateMCPServerSchema performs strictly pure structural validation with ZERO
// network connections or local subprocess execution.
func (s *Service) ValidateMCPServerSchema(_ context.Context, in MCPServerUpsertInput) MCPServerSchemaValidation {
	if strings.TrimSpace(in.Name) == "" {
		return MCPServerSchemaValidation{Valid: false, Error: "name is required"}
	}
	hasURL := strings.TrimSpace(in.URL) != ""
	hasCmd := strings.TrimSpace(in.Command) != ""
	if hasURL == hasCmd {
		return MCPServerSchemaValidation{Valid: false, Error: "specify exactly one of url (remote HTTP) or command (local stdio)"}
	}
	if hasURL {
		u, err := url.Parse(strings.TrimSpace(in.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return MCPServerSchemaValidation{Valid: false, Error: "url must be a valid http:// or https:// URL"}
		}
		return MCPServerSchemaValidation{Valid: true, Transport: "streamable_http", RequiresExecGrant: false}
	}
	return MCPServerSchemaValidation{Valid: true, Transport: "stdio", RequiresExecGrant: true}
}

// UpsertMCPServer creates or updates an upstream MCP server (after approval & recursion check).
func (s *Service) UpsertMCPServer(ctx context.Context, in MCPServerUpsertInput) (MCPServerMetadata, error) {
	if s == nil || s.ext.MCPServers == nil {
		return MCPServerMetadata{}, NewError(CodeServiceUnavailable, "MCP server store unavailable", nil)
	}
	if res := s.ValidateMCPServerSchema(ctx, in); !res.Valid {
		return MCPServerMetadata{}, NewError(CodeValidationFailed, res.Error, nil)
	}
	return s.ext.MCPServers.UpsertServer(ctx, in)
}

// DeleteMCPServer deletes an upstream MCP server (after approval).
func (s *Service) DeleteMCPServer(ctx context.Context, name string) error {
	if s == nil || s.ext.MCPServers == nil {
		return NewError(CodeServiceUnavailable, "MCP server store unavailable", nil)
	}
	return s.ext.MCPServers.DeleteServer(ctx, name)
}

// DecisionDefaults reads decision endpoint defaults.
func (s *Service) DecisionDefaults(ctx context.Context) (map[string]any, error) {
	if s == nil || s.ext.Decisions == nil {
		return nil, NewError(CodeServiceUnavailable, "decisions service unavailable", nil)
	}
	return s.ext.Decisions.Defaults(ctx)
}

// RunDecision executes a decision request (callers enforce destination-bound secret checks first).
func (s *Service) RunDecision(ctx context.Context, in DecisionRunInput) (DecisionRunResult, error) {
	if s == nil || s.ext.Decisions == nil {
		return DecisionRunResult{}, NewError(CodeServiceUnavailable, "decisions service unavailable", nil)
	}
	return s.ext.Decisions.RunDecision(ctx, in)
}

// ObservabilitySnapshot returns redacted operational counts and health metadata.
func (s *Service) ObservabilitySnapshot(ctx context.Context) (ObservabilitySnapshot, error) {
	if s == nil || s.ext.Observability == nil {
		return ObservabilitySnapshot{}, NewError(CodeServiceUnavailable, "observability unavailable", nil)
	}
	return s.ext.Observability.Snapshot(ctx)
}

// ComputerUseState returns read-only computer-use settings (enablement stays desktop-only).
func (s *Service) ComputerUseState(ctx context.Context) (ComputerUseRuntimeState, error) {
	if s == nil || s.ext.ComputerUse == nil {
		return ComputerUseRuntimeState{DesktopOnlyNote: "Computer Use enablement is strictly desktop-only."}, nil
	}
	return s.ext.ComputerUse.State(ctx)
}

// Relaunch executes a desktop-approved relaunch callback.
func (s *Service) Relaunch(ctx context.Context) error {
	if s == nil || s.ext.Relaunch == nil {
		return NewError(CodeServiceUnavailable, "relaunch unavailable in this host", nil)
	}
	return s.ext.Relaunch(ctx)
}

func checkProjectAllowed(projectID string, allowedProjects []string) error {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return NewError(CodeValidationFailed, "project_id is required", nil)
	}
	if len(allowedProjects) > 0 {
		if _, ok := normalizeSet(allowedProjects)[strings.ToLower(projectID)]; !ok {
			return NewError(CodePermissionDenied, "project not authorized for this token", nil)
		}
	}
	return nil
}

func validateRelativePath(rel string) error {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "\\") || strings.Contains(trimmed, "\\") {
		return NewError(CodeValidationFailed, "path must be relative", nil)
	}
	for _, part := range strings.Split(trimmed, "/") {
		if part == ".." {
			return NewError(CodeValidationFailed, "path traversal is not allowed", nil)
		}
	}
	return nil
}
