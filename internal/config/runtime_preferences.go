package config

import (
	"errors"
	"math"
	"slices"
	"strings"
	"unicode"
)

// RuntimePreferences contains only the panels explicitly saved in this
// desktop profile. Missing panels retain their launch values.
type RuntimePreferences struct {
	Tools       *ToolDefaults      `json:"toolDefaults,omitempty"`
	CodeQA      *CodeQAConfig      `json:"codeQA,omitempty"`
	ImageTool   *ImageToolConfig   `json:"imageTool,omitempty"`
	Models      *ModelsConfig      `json:"models,omitempty"`
	SkillState  *SkillStateConfig  `json:"skillState,omitempty"`
	Harness     *HarnessConfig     `json:"harness,omitempty"`
	Archaeology *ArchaeologyConfig `json:"archaeology,omitempty"`
}

// ApplyRuntime validates the entire edit before installing any group. The
// caller treats published maps and slices as immutable launch configuration.
func (c *Config) ApplyRuntime(p RuntimePreferences) error {
	next := *c
	if v := p.Tools; v != nil {
		if err := v.validate(); err != nil {
			return err
		}
		next.EnableTools = v.EnableTools
		next.ToolAllowList = slices.Clone(v.AllowTools)
		next.MaxDiscoveredTools = v.MaxDiscoveredTools
	}
	if v := p.CodeQA; v != nil {
		if err := validateCodeQA(*v); err != nil {
			return err
		}
		next.CodeQA = *v
		applyCodeQADefaults(&next)
		applyCodeQAFallbackDefaults(&next)
	}
	if v := p.ImageTool; v != nil {
		if v.BaseURL != "" && v.Model == "" || strings.TrimSpace(v.Model) != v.Model || len(v.Model) > 512 || strings.IndexFunc(v.Model, unicode.IsControl) >= 0 {
			return errors.New("invalid image model")
		}
		next.ImageTool = *v
	}
	if v := p.Models; v != nil {
		if v.DefaultContextWindowTokens < 0 || v.DefaultContextWindowTokens > math.MaxInt32 {
			return errors.New("invalid default context window")
		}
		for model, tokens := range v.ContextWindows {
			if model == "" || len(model) > 512 || strings.TrimSpace(model) != model || strings.IndexFunc(model, unicode.IsControl) >= 0 || tokens <= 0 || tokens > math.MaxInt32 {
				return errors.New("invalid model context window")
			}
		}
		next.Models = *v
	}
	if v := p.SkillState; v != nil {
		if err := validateSkillStateConfig("skillState", *v); err != nil {
			return err
		}
		next.SkillState = *v
	}
	if v := p.Harness; v != nil {
		if err := validateHarnessConfig("harness", *v); err != nil {
			return err
		}
		if v.MaxRetriesPerStep < 0 || v.MaxToolErrors < 0 || v.Compact.KeepRecentSteps < 0 {
			return errors.New("invalid harness limit")
		}
		var last float64
		for _, cut := range v.Compact.PhaseThresholds {
			if !(cut > last && cut <= 1) {
				return errors.New("invalid harness phase thresholds")
			}
			last = cut
		}
		next.Harness = *v
		applyHarnessConfigDefaults(&next.Harness)
	}
	if v := p.Archaeology; v != nil {
		for _, confidence := range []float64{v.AutoActivate.MinConfidence, v.AutoActivate.ConflictSimilarityFloor, v.Reactor.ConfidenceDropDelta, v.Reactor.ConfidenceFloor} {
			if !(confidence >= 0 && confidence <= 1) {
				return errors.New("invalid archaeology confidence")
			}
		}
		r := v.Retrieval
		if r.TimeoutMs < 0 || r.TimeoutMs > math.MaxInt32 || r.MaxDecisionsPerPrompt < 0 || r.MaxTokensPerPrompt < 0 {
			return errors.New("invalid decision retrieval limits")
		}
		next.Archaeology = *v
	}
	*c = next
	return nil
}
