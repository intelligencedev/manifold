package chat

import (
	"context"
	"fmt"
	"strings"

	"github.com/rs/zerolog/log"

	"manifold/internal/agent"
	"manifold/internal/agent/prompts"
	"manifold/internal/agent/skillstate"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/observability"
	"manifold/internal/persistence"
	"manifold/internal/skills"
	"manifold/internal/tools"
	inputrequesttool "manifold/internal/tools/inputrequest"
	"manifold/internal/tools/specialistcatalog"
)

func promptInstructionOverrides(cfg *config.Config) prompts.InstructionOverrides {
	if cfg == nil {
		return prompts.InstructionOverrides{}
	}
	return prompts.InstructionOverrides{
		BaseSystem:                 cfg.PromptOverrides.BaseSystem,
		MemoryInstructions:         cfg.PromptOverrides.MemoryInstructions,
		ToolDiscoveryInstructions:  cfg.PromptOverrides.ToolDiscoveryInstructions,
		SkillDiscoveryInstructions: cfg.PromptOverrides.SkillDiscoveryInstructions,
		ToolDiscoveryDirective:     cfg.PromptOverrides.ToolDiscoveryDirective,
	}
}

// userPromptContextWithDiscovery appends the per-turn tool-discovery directive
// to the user-prompt context when deferred discovery is active for this agent.
// It goes in the user turn, not the system prompt, so the cached system prefix
// stays byte-identical while the instruction sits next to the live request.
func userPromptContextWithDiscovery(cfg *config.Config, userPromptContext string, enableTools, autoDiscover bool) string {
	if !enableTools || !autoDiscover {
		return userPromptContext
	}
	return prompts.EnsureToolDiscoveryDirective(userPromptContext, promptInstructionOverrides(cfg))
}

// PromptLayers records which optional instruction blocks are active for a run.
// The zero value composes nothing beyond the base prompt.
type PromptLayers struct {
	Memory       bool
	EnableTools  bool
	AutoDiscover bool
	RequestInfo  bool

	// ToolCatalog and AllowTools publish the names an agent can still reach
	// through tool_search. They are layers rather than a separate call at each
	// build site because the catalog is the largest and most volatile part of
	// the prompt: appending it anywhere else is how a run and the settings
	// preview end up disagreeing about what the model receives.
	ToolCatalog tools.Registry
	// ActiveTools is the run's own tool view. Names it already loaded are left
	// out of the published catalog.
	ActiveTools tools.Registry
	AllowTools  []string
}

// ComposeSystemPrompt layers the optional instruction blocks onto a base system
// prompt in the single order every engine builder uses. The settings preview
// calls this too, so what an operator inspects cannot drift from what a run
// actually receives.
//
// The catalog goes last, after the instruction blocks. It is the agent's tool
// reference, and it belongs in the cached prefix: the loaded tools it defines in
// full are fixed for the life of the process, and the names it lists for the
// rest are cheap. The system date is refreshed once per day; context that
// changes per turn belongs in ComposeUserPromptContext.
//
// The skill-discovery block is not included here: it depends on a checked-out
// project and is applied by applySkillsMode after this layering.
func ComposeSystemPrompt(cfg *config.Config, base string, layers PromptLayers) string {
	systemPrompt := prompts.EnsureCurrentDate(base)
	systemPrompt = ensureMemoryInstructions(cfg, systemPrompt, layers.Memory)
	systemPrompt = ensureDiscoveryInstructions(cfg, systemPrompt, layers.EnableTools, layers.AutoDiscover)
	systemPrompt = ensureRequestInfoInstructions(systemPrompt, layers.EnableTools, layers.RequestInfo)
	return ensureToolCatalog(systemPrompt, layers)
}

// ensureToolCatalog gates the catalog on the same switch as the [tool_discovery]
// block. Publishing names the model was never told how to load, or telling it
// how to load names it was never given, are both half-configurations.
func ensureToolCatalog(systemPrompt string, layers PromptLayers) string {
	if !layers.EnableTools || !layers.AutoDiscover || layers.ToolCatalog == nil {
		return systemPrompt
	}
	return tools.AppendDiscoveryCatalogWithActive(systemPrompt, layers.ToolCatalog, layers.ActiveTools, layers.AllowTools)
}

// ComposeUserPromptContext appends the per-turn blocks to the user-turn context,
// which the engine folds into the live user message under [RUNTIME CONTEXT].
// Only the discovery directive belongs here: it is the per-turn procedure, and
// instructions adjacent to the live request are followed far more reliably than
// the same text buried in a long preamble.
func ComposeUserPromptContext(cfg *config.Config, base string, layers PromptLayers) string {
	return userPromptContextWithDiscovery(cfg, base, layers.EnableTools, layers.AutoDiscover)
}

func ensureDiscoveryInstructions(cfg *config.Config, systemPrompt string, enableTools, autoDiscover bool) string {
	if enableTools && autoDiscover {
		return prompts.EnsureToolDiscoveryInstructions(systemPrompt, promptInstructionOverrides(cfg))
	}
	return systemPrompt
}

func ensureRequestInfoInstructions(systemPrompt string, enableTools, requestInfo bool) string {
	if enableTools && requestInfo {
		return prompts.EnsureRequestInfoInstructions(systemPrompt)
	}
	return systemPrompt
}

func ensureMemoryInstructions(cfg *config.Config, systemPrompt string, enabled bool) string {
	if enabled {
		return prompts.EnsureMemoryInstructions(systemPrompt, promptInstructionOverrides(cfg))
	}
	return systemPrompt
}

// applySkillsMode wires progressive skill disclosure. The [available_skills]
// metadata block is the ambient trigger surface — a skill fires when the model
// recognizes the task in its one-line description, so it must always be
// visible, and it goes in the system prompt where it is cached rather than in
// the user turn where it was re-sent at full price on every message. It is
// inserted before [available_tools]: the skill set is stable for the session
// while the MCP tool population is not, and the cache splitter keeps stable
// content in the prefix segment.
//
// Everything deeper is on demand: skill_read(skill_id) opens SKILL.md, and a
// skill's references and scripts load only when SKILL.md points at them.
// skill_search remains for enumeration, not as a prerequisite for knowing that
// skills exist.
func applySkillsMode(deps Deps, toolReg tools.Registry, systemPrompt, projectDir string, enableTools, autoDiscover bool) (tools.Registry, string) {
	if strings.TrimSpace(projectDir) == "" {
		return toolReg, systemPrompt
	}
	cached, err := prompts.CachedSkillsForProject(projectDir)
	if err != nil || cached == nil || len(cached.Skills) == 0 {
		return toolReg, systemPrompt
	}
	withSkillTools := enableTools && deps.NewSkillReadTool != nil

	// Both the instructions and the metadata belong to the stable prefix, so
	// they are layered onto it and the volatile tool catalog is re-appended
	// after them.
	prefix, toolCatalog := tools.SplitAtDiscoveryCatalog(systemPrompt)
	if withSkillTools {
		prefix = prompts.EnsureSkillDiscoveryInstructions(prefix, promptInstructionOverrides(deps.Cfg))
	}
	systemPrompt = combinePromptSections(prefix, cached.RenderedPrompt, toolCatalog)

	if !withSkillTools {
		return toolReg, systemPrompt
	}
	if toolReg == nil {
		toolReg = tools.NewRegistry()
	}
	skillTools := []tools.Tool{deps.NewSkillReadTool(projectDir)}
	if autoDiscover && deps.NewSkillSearchTool != nil {
		skillTools = append(skillTools, deps.NewSkillSearchTool(projectDir))
	}
	return tools.NewOverlayRegistry(toolReg, skillTools...), systemPrompt
}

// applySkillStateMode switches the engine into the SKILL.state loop when the
// requested skill declares state-mode execution and the feature is enabled.
// Anything short of a complete, usable specification leaves the engine on the
// normal transcript loop, so a misconfigured skill degrades rather than fails.
func applySkillStateMode(deps Deps, eng *agent.Engine, projectDir, skillID string) {
	if eng == nil || deps.Cfg == nil || !deps.Cfg.SkillState.Enabled {
		return
	}
	skillID = strings.TrimSpace(skillID)
	if skillID == "" || strings.TrimSpace(projectDir) == "" {
		return
	}
	cached, err := prompts.CachedSkillsForProject(projectDir)
	if err != nil || cached == nil {
		return
	}
	md, ok := findSkillByID(cached, skillID)
	if !ok || !md.Execution.IsState() {
		return
	}
	instructions, err := skills.Instructions(md)
	if err != nil || strings.TrimSpace(instructions) == "" {
		log.Warn().Err(err).Str("skill_id", skillID).Msg("skillstate_instructions_unavailable")
		return
	}

	run := SkillStateRunConfig(deps.Cfg.SkillState)
	// The skill author knows its horizon, so per-skill bounds win; config still
	// decides whether state mode runs at all.
	if md.Execution.MaxSteps > 0 {
		run.MaxSteps = md.Execution.MaxSteps
	}
	if md.Execution.MaxRetriesPerStep > 0 {
		run.MaxRetriesPerStep = md.Execution.MaxRetriesPerStep
	}
	if md.Execution.Strict {
		run.Strict = true
	}

	eng.SkillStateEnabled = true
	eng.SkillStateConfig = run
	eng.SkillStateSpec = skillstate.Spec{
		SkillID:      md.SkillID,
		Name:         md.Name,
		Instructions: instructions,
		Schema:       md.Execution.Schema,
		InitialState: md.Execution.InitialState,
	}
	log.Info().Str("skill_id", md.SkillID).Int("max_steps", run.MaxSteps).Msg("skillstate_mode_enabled")
}

func findSkillByID(cached *skills.CachedSkills, skillID string) (skills.Metadata, bool) {
	for _, md := range cached.Skills {
		if md.SkillID == skillID {
			return md, true
		}
	}
	return skills.Metadata{}, false
}

func combinePromptSections(parts ...string) string {
	sections := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			sections = append(sections, trimmed)
		}
	}
	return strings.Join(sections, "\n\n")
}

func withInputRequestTool(reg tools.Registry, enabled bool) tools.Registry {
	if !enabled {
		return reg
	}
	if reg == nil {
		reg = tools.NewRegistry()
	}
	return tools.NewOverlayRegistry(reg, inputrequesttool.New())
}

// withSpecialistCatalogTool binds list_active_specialists to the registry that
// actually scopes this run. The base tool registry carries a server-wide
// instance; overlaying here is what makes a per-user run list that user's
// specialists and a team run list only that team's members. Dispatch resolves
// the overlay first, so the scoped lister wins.
func withSpecialistCatalogTool(reg tools.Registry, lister specialistcatalog.Lister, teamLister specialistcatalog.TeamLister, enabled bool) tools.Registry {
	if !enabled || lister == nil {
		return reg
	}
	if reg == nil {
		reg = tools.NewRegistry()
	}
	return tools.NewOverlayRegistry(reg, specialistcatalog.New(lister).WithTeamLister(teamLister))
}

// teamCatalogAdapter lists one owner's teams from the team store.
type teamCatalogAdapter struct {
	store  persistence.SpecialistTeamsStore
	userID int64
}

func (l teamCatalogAdapter) ActiveTeams(ctx context.Context) []specialistcatalog.Team {
	teams, err := l.store.List(ctx, l.userID)
	if err != nil {
		observability.LoggerWithTrace(ctx).Warn().Err(err).Msg("team_catalog_list_failed")
		return nil
	}
	out := make([]specialistcatalog.Team, 0, len(teams))
	for _, team := range teams {
		out = append(out, specialistcatalog.Team{
			Name:        team.Name,
			Description: team.Description,
		})
	}
	return out
}

// NewTeamLister lists owner's teams for list_active_specialists. It returns nil
// without a store, which leaves teams out of the tool's description and result.
func NewTeamLister(store persistence.SpecialistTeamsStore, owner int64) specialistcatalog.TeamLister {
	if store == nil {
		return nil
	}
	return teamCatalogAdapter{store: store, userID: owner}
}

func modelLabel(name, model string) string {
	if strings.TrimSpace(model) == "" {
		return name
	}
	return fmt.Sprintf("%s:%s", name, model)
}

func summaryContextSize(deps Deps, configured int, model string) int {
	if configured <= 0 && deps.Cfg != nil {
		configured = deps.Cfg.SummaryContextWindowTokens
	}
	return llm.ResolveContextWindow(model, configured)
}
