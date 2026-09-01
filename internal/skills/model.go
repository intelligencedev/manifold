package skills

import "manifold/internal/agent/skillstate"

// ExecutionMode selects how a skill runs.
type ExecutionMode string

const (
	// ExecutionModeDefault runs the skill through the normal transcript loop.
	ExecutionModeDefault ExecutionMode = ""
	// ExecutionModeState runs the skill through the SKILL.state loop, where an
	// explicit execution state replaces the conversation history.
	ExecutionModeState ExecutionMode = "state"
)

// ExecutionSpec is the optional `execution:` frontmatter block. It is nil for
// the overwhelming majority of skills, which are plain instructions.
type ExecutionSpec struct {
	Mode              ExecutionMode
	MaxSteps          int
	MaxRetriesPerStep int
	Strict            bool
	// Schema declares the top-level shape of the execution state. It is
	// validated at load time so a malformed schema surfaces in the skills list
	// rather than at run time.
	Schema skillstate.Schema
	// InitialState seeds the execution state. Values are normalized to their
	// JSON forms so a seeded state and a patched state compare consistently.
	InitialState map[string]any
}

// IsState reports whether the skill opts into state-mode execution.
func (e *ExecutionSpec) IsState() bool {
	return e != nil && e.Mode == ExecutionModeState
}

// Source represents the location precedence of a skill.
// Higher-precedence sources are considered first and win during deduplication.
type Source string

const (
	SourceProject  Source = "project"
	SourceManifold Source = "manifold"
	SourceAgents   Source = "agents"
)

// Metadata contains the minimal information needed to expose a skill to an LLM.
type Metadata struct {
	SkillID          string
	Name             string
	Description      string
	ShortDescription string
	Path             string
	Source           Source
	SkillDir         string
	// Execution carries the optional `execution:` block. Nil means the skill
	// runs through the default loop.
	Execution *ExecutionSpec
}

// Error captures a load or parse failure for a single skill file.
type Error struct {
	Path    string
	Message string
}

// LoadOutcome is the aggregated result of a skills load operation.
type LoadOutcome struct {
	Skills []Metadata
	Errors []Error
}
