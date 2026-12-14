package agentd

import "manifold/internal/config"

// Decode only local budgets and deadlines. A picked file must never toggle
// network access, run a command or change a model destination.
type legacyBudgets struct {
	Models   *config.ModelsConfig `yaml:"models"`
	Agent    *int                 `yaml:"agentRunTimeoutSeconds"`
	Stream   *int                 `yaml:"streamRunTimeoutSeconds"`
	Workflow *int                 `yaml:"workflowTimeoutSeconds"`
	Output   *int                 `yaml:"outputTruncateBytes"`
	Tokens   *int                 `yaml:"toolOutputTokenLimit"`
	Lex      *struct {
		Enabled *bool `yaml:"enabled"`
		Level   *int  `yaml:"level"`
		Zones   *int  `yaml:"zones"`
		Current *int  `yaml:"currentRequestMaxLevel"`
	} `yaml:"lexMinify"`
}

func (p legacyBudgets) merge(doc *settingsDocument) {
	if doc.Runtime.Models == nil {
		doc.Runtime.Models = p.Models
	}
	var t launchTuning
	if doc.Tuning != nil {
		t = *doc.Tuning
	}
	if t.AgentRunTimeoutSeconds == nil {
		t.AgentRunTimeoutSeconds = p.Agent
	}
	if t.StreamRunTimeoutSeconds == nil {
		t.StreamRunTimeoutSeconds = p.Stream
	}
	if t.WorkflowTimeoutSeconds == nil {
		t.WorkflowTimeoutSeconds = p.Workflow
	}
	if t.OutputTruncateBytes == nil {
		t.OutputTruncateBytes = p.Output
	}
	if t.ToolOutputTokenLimit == nil {
		t.ToolOutputTokenLimit = p.Tokens
	}
	if l := p.Lex; l != nil {
		if t.LexMinifyEnabled == nil {
			t.LexMinifyEnabled = l.Enabled
		}
		if t.LexMinifyLevel == nil {
			t.LexMinifyLevel = l.Level
		}
		if t.LexMinifyZones == nil {
			t.LexMinifyZones = l.Zones
		}
		if t.LexMinifyCurrentRequestMaxLevel == nil {
			t.LexMinifyCurrentRequestMaxLevel = l.Current
		}
	}
	if t != (launchTuning{}) {
		doc.Tuning = &t
	}
}

func (p legacyBudgets) valid() bool {
	var doc settingsDocument
	p.merge(&doc)
	return validRuntime(doc.Runtime) && (doc.Tuning == nil || doc.Tuning.apply(&config.Config{}) == nil)
}
