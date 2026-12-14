package agentd

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/llm"
	"manifold/internal/llm/budget"

	"github.com/rs/zerolog/log"
)

// zeroMemMinExcerptTokens is the smallest excerpt worth rendering; below it
// the section stops and notes how many excerpts it left out.
const zeroMemMinExcerptTokens = 32

// renderZeroMemSection formats the evidence set with provenance and returns it
// with the number of excerpts rendered. Raw trace text is quoted verbatim;
// nothing is summarized or rewritten. With maxTokens > 0 the section stays
// within that budget: each excerpt is capped at a third of it, so one long
// message cannot crowd out the rest, an excerpt over its share keeps its head
// and tail, and excerpts that no longer fit are counted in a closing note.
func renderZeroMemSection(res zeromem.QueryResult, maxTokens int, linkVerifiedTools bool) (string, []memory.RenderedPassage) {
	var passages []memory.RenderedPassage
	var b strings.Builder
	b.WriteString("## Retrieved Conversation Evidence (Zero-Mem)\n\n")
	if len(res.Evidence) > 0 && res.Evidence[0].Role == "proposal" {
		b.WriteString("User suggestions from project history. These excerpts describe proposed changes.\n")
	} else if len(res.Evidence) > 0 && res.Evidence[0].Role == "project record" {
		fmt.Fprintf(&b, "Route: %s. Project records give the user-reported value for the requested time. Other excerpts provide context.\n", res.Route)
	} else {
		fmt.Fprintf(&b, "Route: %s. Verbatim excerpts from prior conversations, most relevant first.\n", res.Route)
	}
	if res.SemanticProfile.QuestionCount > 0 || res.SemanticProfile.FallbackReason != "disabled" {
		fmt.Fprintf(&b, "Semantic profile: questions=%d applied=%t fallback=%s duration_ms=%d model=%s question_version=%s threshold_profile=%s usage=%d/%d.\n", res.SemanticProfile.QuestionCount, res.SemanticProfile.Applied, res.SemanticProfile.FallbackReason, res.SemanticProfile.Duration.Milliseconds(), res.SemanticProfile.Model, res.SemanticProfile.QuestionVersion, res.SemanticProfile.ThresholdProfile, res.SemanticProfile.InputTokens, res.SemanticProfile.OutputTokens)
	}
	if res.Semantic.CandidateCount > 0 {
		fmt.Fprintf(&b, "Semantic selection: candidates=%d questions=%d applied=%t fallback=%s sufficiency=%s entity_matches=%d duration_ms=%d model=%s question_version=%s threshold_profile=%s usage=%d/%d.\n", res.Semantic.CandidateCount, res.Semantic.QuestionCount, res.Semantic.Applied, res.Semantic.FallbackReason, res.Semantic.Sufficiency, len(res.Semantic.EntityMatches), res.Semantic.Duration.Milliseconds(), res.Semantic.Model, res.Semantic.QuestionVersion, res.Semantic.ThresholdProfile, res.Semantic.InputTokens, res.Semantic.OutputTokens)
	}
	omittedNote := func(n int) string {
		return fmt.Sprintf("[%d more excerpts omitted to fit the memory budget]\n", n)
	}
	// Keep room for the closing note so adding it never overshoots the budget.
	remaining := maxTokens - llm.EstimateTokens(b.String()) - llm.EstimateTokens(omittedNote(len(res.Evidence)))
	perExcerpt := maxTokens / 3
	for i, e := range res.Evidence {
		ts := time.Unix(e.TS, 0).UTC().Format("2006-01-02")
		prefix := fmt.Sprintf("- [%s] (%s, session %s, %s): ", e.Role, ts, shortSessionID(e.SessionID), e.Speaker)
		text := e.Text
		if maxTokens > 0 {
			available := min(remaining, perExcerpt) - llm.EstimateTokens(prefix)
			if available < zeroMemMinExcerptTokens {
				b.WriteString(omittedNote(len(res.Evidence) - i))
				return b.String(), passages
			}
			text, _ = budget.TruncateMiddle(text, available*budget.ApproxCharsPerToken, func(removedRunes int) string {
				return fmt.Sprintf(" ...[~%d tokens omitted]... ", (removedRunes+budget.ApproxCharsPerToken-1)/budget.ApproxCharsPerToken)
			})
			remaining -= llm.EstimateTokens(prefix + text)
		}
		passage := memory.RenderedPassage{ID: e.TurnID, Text: prefix + text, End: b.Len() + len(prefix) + len(text)}
		passage.ProjectVersion = e.ProjectVersion
		passage.SelectionReason = e.SelectionReason
		if e.ProjectVersion != "" && text != e.Text {
			passage.SelectionReason += " (excerpt shortened)"
		}
		if linkVerifiedTools && e.Speaker == "tool" {
			identifyRenderedTool(&passage, e.Text, text == e.Text)
		}
		passages = append(passages, passage)
		b.WriteString(prefix)
		b.WriteString(text)
		b.WriteString("\n")
	}
	return b.String(), passages
}

// Keep the full-result digest only when all of the tool result reached the
// prompt and a gate name identifies one observation within the result.
func identifyRenderedTool(p *memory.RenderedPassage, raw string, complete bool) {
	var envelope struct {
		Content string `json:"content"`
		ToolID  string `json:"tool_id"`
	}
	if json.Unmarshal([]byte(raw), &envelope) != nil || envelope.ToolID == "" {
		return
	}
	p.ToolCallID = envelope.ToolID
	if !complete {
		return
	}
	var result struct {
		Gates []struct {
			Name string `json:"name"`
		} `json:"gates"`
	}
	if json.Unmarshal([]byte(envelope.Content), &result) != nil || len(result.Gates) == 0 {
		return
	}
	names := make(map[string]bool, len(result.Gates))
	for _, gate := range result.Gates {
		if names[gate.Name] {
			return
		}
		names[gate.Name] = true
	}
	p.ToolDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(envelope.Content)))
}

func zeroMemDiagnostics(res zeromem.QueryResult) memory.ZeroMemDiagnostics {
	selection := res.Semantic
	profile := res.SemanticProfile
	fallback := selection.FallbackReason
	if fallback == "disabled" || fallback == "" {
		fallback = profile.FallbackReason
	}
	model := selection.Model
	if model == "" {
		model = profile.Model
	}
	requestID := selection.RequestID
	if requestID == "" {
		requestID = profile.RequestID
	}
	version := selection.QuestionVersion
	if version == "" {
		version = profile.QuestionVersion
	}
	thresholdProfile := selection.ThresholdProfile
	if thresholdProfile == "" {
		thresholdProfile = profile.ThresholdProfile
	}
	return memory.ZeroMemDiagnostics{
		CandidateCount:     selection.CandidateCount,
		QuestionCount:      profile.QuestionCount + selection.QuestionCount,
		Applied:            selection.Applied || profile.Applied,
		FallbackReason:     fallback,
		Sufficiency:        selection.Sufficiency,
		DurationMs:         (profile.Duration + selection.Duration).Milliseconds(),
		Model:              model,
		RequestID:          requestID,
		QuestionVersion:    version,
		ThresholdProfile:   thresholdProfile,
		InputTokens:        profile.InputTokens + selection.InputTokens,
		OutputTokens:       profile.OutputTokens + selection.OutputTokens,
		Suppressed:         len(selection.Suppressed),
		EntityMatches:      len(selection.EntityMatches),
		AttributionMatches: len(selection.Attribution),
		SnapshotRevision:   res.SnapshotRevision,
		SnapshotFresh:      res.SnapshotFresh,
		IndexedTurns:       res.IndexedTurns,
		IndexSyncStatus:    res.IndexSyncStatus,
		IndexSkippedTurns:  res.IndexSkippedTurns,
	}
}

func logZeroMemQuery(userID int64, sessionID, mode, provider string, res zeromem.QueryResult) {
	profile := res.SemanticProfile
	selection := res.Semantic
	diagnostics := zeroMemDiagnostics(res)
	event := log.Info()
	if diagnostics.FallbackReason != "" && diagnostics.FallbackReason != "disabled" && diagnostics.FallbackReason != "no_candidates" {
		event = log.Warn()
	}
	if strings.TrimSpace(provider) == "" {
		provider = "unconfigured"
	}
	event.
		Int64("user_id", userID).
		Str("session_id", sessionID).
		Str("mode", mode).
		Str("provider", provider).
		Str("model", diagnostics.Model).
		Str("request_id", diagnostics.RequestID).
		Int("candidate_count", diagnostics.CandidateCount).
		Int("question_count", diagnostics.QuestionCount).
		Bool("applied", diagnostics.Applied).
		Str("fallback_reason", diagnostics.FallbackReason).
		Str("sufficiency", diagnostics.Sufficiency).
		Int64("duration_ms", diagnostics.DurationMs).
		Int("input_tokens", diagnostics.InputTokens).
		Int("output_tokens", diagnostics.OutputTokens).
		Int("selected_count", len(selection.Selected)).
		Interface("selected_turns", semanticTurnIDs(selection.Selected)).
		Int("suppressed_count", diagnostics.Suppressed).
		Interface("suppressed_turns", sortedSemanticIDs(selection.Suppressed)).
		Int("entity_match_count", diagnostics.EntityMatches).
		Int("attribution_match_count", diagnostics.AttributionMatches).
		Int("profile_question_count", profile.QuestionCount).
		Int("selection_question_count", selection.QuestionCount).
		Str("profile_model", profile.Model).
		Str("profile_request_id", profile.RequestID).
		Int("profile_input_tokens", profile.InputTokens).
		Int("profile_output_tokens", profile.OutputTokens).
		Int64("profile_duration_ms", profile.Duration.Milliseconds()).
		Str("selection_model", selection.Model).
		Str("selection_request_id", selection.RequestID).
		Int("selection_input_tokens", selection.InputTokens).
		Int("selection_output_tokens", selection.OutputTokens).
		Int64("selection_duration_ms", selection.Duration.Milliseconds()).
		Uint64("snapshot_revision", diagnostics.SnapshotRevision).
		Bool("snapshot_fresh", diagnostics.SnapshotFresh).
		Int("indexed_turns", diagnostics.IndexedTurns).
		Str("index_sync_status", diagnostics.IndexSyncStatus).
		Int("index_skipped_turns", diagnostics.IndexSkippedTurns).
		Int("in_prompt_excluded_turns", res.ExcludedTurns).
		Msg("zeromem_query")
}

func semanticTurnIDs(selected []zeromem.Selected) []uint32 {
	ids := make([]uint32, 0, len(selected))
	for _, item := range selected {
		ids = append(ids, item.Turn)
	}
	return ids
}

func sortedSemanticIDs(ids map[uint32]bool) []uint32 {
	result := make([]uint32, 0, len(ids))
	for id, suppressed := range ids {
		if suppressed {
			result = append(result, id)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result
}

func shortSessionID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
