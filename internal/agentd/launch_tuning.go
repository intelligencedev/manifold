package agentd

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"manifold/internal/config"
)

// Only explicit edits override launch defaults. Pointers distinguish clearing
// a list, disabling an option and restoring a zero timeout from no preference.
type launchTuning struct {
	AgentRunTimeoutSeconds              *int      `json:"agentRunTimeoutSeconds,omitempty"`
	StreamRunTimeoutSeconds             *int      `json:"streamRunTimeoutSeconds,omitempty"`
	WorkflowTimeoutSeconds              *int      `json:"workflowTimeoutSeconds,omitempty"`
	MaxCommandSeconds                   *int      `json:"maxCommandSeconds,omitempty"`
	OutputTruncateBytes                 *int      `json:"outputTruncateBytes,omitempty"`
	ToolOutputTokenLimit                *int      `json:"toolOutputTokenLimit,omitempty"`
	MaxTerminalSessions                 *int      `json:"maxTerminalSessions,omitempty"`
	MaxTerminalRuntimeSeconds           *int      `json:"maxTerminalRuntimeSeconds,omitempty"`
	TerminalIdleTTLSeconds              *int      `json:"terminalIdleTTLSeconds,omitempty"`
	TerminalOutputBufferBytes           *int      `json:"terminalOutputBufferBytes,omitempty"`
	LexMinifyEnabled                    *bool     `json:"lexMinifyEnabled,omitempty"`
	LexMinifyLevel                      *int      `json:"lexMinifyLevel,omitempty"`
	LexMinifyZones                      *int      `json:"lexMinifyZones,omitempty"`
	LexMinifyCurrentRequestMaxLevel     *int      `json:"lexMinifyCurrentRequestMaxLevel,omitempty"`
	EmbedInstructionMode                *string   `json:"embedInstructionMode,omitempty"`
	EmbedInstructionFormat              *string   `json:"embedInstructionFormat,omitempty"`
	EmbedDefaultQueryInstruction        *string   `json:"embedDefaultQueryInstruction,omitempty"`
	EmbedRAGQueryInstruction            *string   `json:"embedRagQueryInstruction,omitempty"`
	EmbedEvolvingMemoryQueryInstruction *string   `json:"embedEvolvingMemoryQueryInstruction,omitempty"`
	EmbedTransitQueryInstruction        *string   `json:"embedTransitQueryInstruction,omitempty"`
	BlockBinaries                       *string   `json:"blockBinaries,omitempty"`
	SandboxReadPaths                    *[]string `json:"sandboxReadPaths,omitempty"`
	SandboxNetworkAllowedDomains        *[]string `json:"sandboxNetworkAllowedDomains,omitempty"`
	SandboxNetworkEnabled               *bool     `json:"sandboxNetworkEnabled,omitempty"`
	SandboxFailIfUnavailable            *bool     `json:"sandboxFailIfUnavailable,omitempty"`
}

func putOption[T any](target *T, value *T) {
	if value != nil {
		*target = *value
	}
}

func (p launchTuning) apply(c *config.Config) error {
	for _, limit := range []*int{p.AgentRunTimeoutSeconds, p.StreamRunTimeoutSeconds, p.WorkflowTimeoutSeconds, p.MaxCommandSeconds, p.OutputTruncateBytes, p.MaxTerminalSessions, p.MaxTerminalRuntimeSeconds, p.TerminalIdleTTLSeconds, p.TerminalOutputBufferBytes, p.LexMinifyZones} {
		if limit != nil && (*limit < 0 || *limit > math.MaxInt32) {
			return errSetupInvalid
		}
	}
	if limit := p.ToolOutputTokenLimit; limit != nil && (*limit < -1 || *limit > math.MaxInt32) {
		return errSetupInvalid
	}
	for _, level := range []*int{p.LexMinifyLevel, p.LexMinifyCurrentRequestMaxLevel} {
		if level != nil && (*level < 0 || *level > config.MaxLexMinifyLevel) {
			return errSetupInvalid
		}
	}
	if p.EmbedInstructionMode != nil || p.EmbedInstructionFormat != nil {
		check := agentdSettings{EmbedInstructionMode: "auto", EmbedInstructionFormat: "qwen"}
		putOption(&check.EmbedInstructionMode, p.EmbedInstructionMode)
		putOption(&check.EmbedInstructionFormat, p.EmbedInstructionFormat)
		if err := validateEmbeddingInstructionSettings(check); err != nil {
			return errSetupInvalid
		}
	}
	if p.BlockBinaries != nil {
		names, err := parseBlockBinaries(*p.BlockBinaries)
		if err != nil {
			return errSetupInvalid
		}
		c.Exec.BlockBinaries = names
	}
	if p.SandboxReadPaths != nil {
		for _, path := range *p.SandboxReadPaths {
			if !filepath.IsAbs(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
				return errSetupInvalid
			}
		}
		c.Exec.Sandbox.ReadPaths = slices.Clone(*p.SandboxReadPaths)
	}
	if p.SandboxNetworkAllowedDomains != nil {
		for _, host := range *p.SandboxNetworkAllowedDomains {
			if host == "" || strings.ContainsAny(host, "/\\@?#") || strings.IndexFunc(host, unicode.IsSpace) >= 0 || strings.IndexFunc(host, unicode.IsControl) >= 0 {
				return errSetupInvalid
			}
		}
		c.Exec.Sandbox.Network.AllowedDomains = slices.Clone(*p.SandboxNetworkAllowedDomains)
	}
	if p.SandboxNetworkEnabled != nil {
		c.Exec.Sandbox.Network.Enabled = boolPtr(*p.SandboxNetworkEnabled)
	}
	if p.SandboxFailIfUnavailable != nil {
		c.Exec.Sandbox.FailIfUnavailable = boolPtr(*p.SandboxFailIfUnavailable)
	}
	putOption(&c.AgentRunTimeoutSeconds, p.AgentRunTimeoutSeconds)
	putOption(&c.StreamRunTimeoutSeconds, p.StreamRunTimeoutSeconds)
	putOption(&c.WorkflowTimeoutSeconds, p.WorkflowTimeoutSeconds)
	putOption(&c.Exec.MaxCommandSeconds, p.MaxCommandSeconds)
	putOption(&c.OutputTruncateByte, p.OutputTruncateBytes)
	putOption(&c.ToolOutputTokenLimit, p.ToolOutputTokenLimit)
	putOption(&c.Exec.MaxTerminalSessions, p.MaxTerminalSessions)
	putOption(&c.Exec.MaxTerminalRuntimeSeconds, p.MaxTerminalRuntimeSeconds)
	putOption(&c.Exec.TerminalIdleTTLSeconds, p.TerminalIdleTTLSeconds)
	putOption(&c.Exec.TerminalOutputBufferBytes, p.TerminalOutputBufferBytes)
	putOption(&c.LexMinify.Enabled, p.LexMinifyEnabled)
	putOption(&c.LexMinify.Level, p.LexMinifyLevel)
	putOption(&c.LexMinify.Zones, p.LexMinifyZones)
	putOption(&c.LexMinify.CurrentRequestMaxLevel, p.LexMinifyCurrentRequestMaxLevel)
	putOption(&c.Embedding.Instructions.Mode, p.EmbedInstructionMode)
	putOption(&c.Embedding.Instructions.Format, p.EmbedInstructionFormat)
	putOption(&c.Embedding.Instructions.DefaultQuery, p.EmbedDefaultQueryInstruction)
	putOption(&c.Embedding.Instructions.RAGQuery, p.EmbedRAGQueryInstruction)
	putOption(&c.Embedding.Instructions.EvolvingMemoryQuery, p.EmbedEvolvingMemoryQueryInstruction)
	putOption(&c.Embedding.Instructions.TransitQuery, p.EmbedTransitQueryInstruction)
	if c.LexMinify.Enabled && c.LexMinify.Level == 0 {
		c.LexMinify.Level = config.RecommendedLexMinifyLevel
	}
	return nil
}

func (a *app) saveLaunchTuning(w http.ResponseWriter, r *http.Request, raw map[string]json.RawMessage, revision uint64) {
	if !desktopEditAllowed(w, r, a.singleUser, raw, "") {
		return
	}
	delete(raw, "settingsRevision")
	if len(raw) == 0 {
		writeError(w, 400, errSetupInvalid)
		return
	}
	for _, v := range raw {
		if string(v) == "null" {
			writeError(w, 400, errSetupInvalid)
			return
		}
	}
	// Decode into unshared storage so even a stale update cannot mutate a
	// published pointer or the previous settings document.
	var next launchTuning
	seed, _ := json.Marshal(a.desktopSettings.current.Tuning)
	patch, _ := json.Marshal(raw)
	dec := json.NewDecoder(bytes.NewReader(patch))
	dec.DisallowUnknownFields()
	if json.Unmarshal(seed, &next) != nil || dec.Decode(&next) != nil || next.apply(&config.Config{}) != nil {
		writeError(w, 400, errors.New("Check the limits, paths and allowed domains."))
		return
	}
	if a.commitDesktopEdit(w, revision, func(doc *settingsDocument) { doc.Tuning = &next }) {
		w.Header().Set("X-Needs-Restart", "true")
		writeJSON(w, http.StatusOK, a.currentAgentdSettings())
	}
}
