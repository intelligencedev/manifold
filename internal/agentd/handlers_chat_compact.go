package agentd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/rs/zerolog/log"

	"manifold/internal/agent/memory"
	persist "manifold/internal/persistence"
	"manifold/internal/specialists"
)

type chatCompactRequestBody struct {
	Specialist string `json:"specialist,omitempty"`
	Team       string `json:"team,omitempty"`
	// Group is accepted as an alias of team for parity with other chat routes.
	Group string `json:"group,omitempty"`
}

func (a *app) handleChatCompact(w http.ResponseWriter, r *http.Request, userID *int64, sessionID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if a.chatMemory == nil {
		http.Error(w, "chat memory unavailable", http.StatusServiceUnavailable)
		return
	}

	sess, err := a.chatStore.GetSession(r.Context(), userID, sessionID)
	if err != nil {
		writeChatDetailStoreError(w, r, err, sessionID, "get_chat_session")
		return
	}

	target, statusCode, err := a.resolveChatCompactTarget(r, sess)
	if err != nil {
		if statusCode == 0 {
			statusCode = http.StatusBadRequest
		}
		http.Error(w, err.Error(), statusCode)
		return
	}

	owner := systemUserID
	if userID != nil {
		owner = *userID
	}

	targetProvider, targetModel, targetContextWindowTokens, statusCode, err := a.debugMemoryTargetProvider(r.Context(), owner, sessionID, target)
	if err != nil {
		if statusCode == 0 {
			statusCode = http.StatusInternalServerError
		}
		if statusCode >= http.StatusInternalServerError {
			log.Error().Err(err).Str("session", sessionID).Msg("chat_compact_resolve_target")
			http.Error(w, "internal server error", statusCode)
			return
		}
		http.Error(w, err.Error(), statusCode)
		return
	}

	policy := memory.SummaryPolicy{
		TargetContextWindowTokens:    targetContextWindowTokens,
		PlainTextContextWindowTokens: a.cfg.Summary.PlainTextContextWindowTokens,
		InputTokenCeiling:            a.cfg.Summary.InputTokenCeiling,
		PostCompactionPercent:        a.cfg.Summary.PostCompactionPercent,
	}
	result, err := a.chatMemory.CompactSession(r.Context(), userID, sessionID, targetProvider, targetModel, policy)
	if err != nil {
		log.Error().Err(err).Str("session", sessionID).Msg("chat_compact_failed")
		// Summarizer/config issues are client-visible; avoid 500 for "unavailable".
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeChatJSON(w, result, "encode_chat_compact")
}

func (a *app) resolveChatCompactTarget(r *http.Request, sess persist.ChatSession) (chatDispatchTarget, int, error) {
	target := resolveChatDispatchTarget(r.URL.Query())

	body, err := decodeChatCompactBody(r)
	if err != nil {
		return chatDispatchTarget{}, http.StatusBadRequest, err
	}
	if target.SpecialistName == "" {
		target.SpecialistName = strings.TrimSpace(body.Specialist)
	}
	if target.TeamName == "" {
		target.TeamName = strings.TrimSpace(body.Team)
	}
	if target.TeamName == "" {
		target.TeamName = strings.TrimSpace(body.Group)
	}

	// Fall back to the session's last active target so /compact follows the
	// currently selected orchestrator/specialist/team in the chat UI.
	if target.SpecialistName == "" {
		target.SpecialistName = strings.TrimSpace(sess.ActiveSpecialist)
	}
	if target.TeamName == "" {
		target.TeamName = strings.TrimSpace(sess.ActiveTeam)
	}
	if strings.EqualFold(target.SpecialistName, specialists.OrchestratorName) {
		// Empty specialist means orchestrator build path via describeChatTarget fallback.
		target.SpecialistName = ""
	}
	return target, 0, nil
}

func decodeChatCompactBody(r *http.Request) (chatCompactRequestBody, error) {
	var body chatCompactRequestBody
	if r.Body == nil {
		return body, nil
	}
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return body, nil
		}
		return body, err
	}
	return body, nil
}
