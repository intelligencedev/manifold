package agentd

import (
	"context"
	"manifold/internal/llm/budget"
	"net/http"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"

	"manifold/internal/agent/memory"
	"manifold/internal/auth"
	"manifold/internal/llm"
	"manifold/internal/persistence"
)

type evolvingMemorySessionStore interface {
	ListSessions(ctx context.Context, userID int64) ([]string, error)
}

// memoryPlanResponse exposes how chat memory is currently sizing history for a session.
// It mirrors the heuristics in internal/agent/memory.Manager and Engine.maybeSummarize.
type memoryPlanResponse struct {
	ContextWindowTokens    int `json:"contextWindowTokens"`
	ReserveBufferTokens    int `json:"reserveBufferTokens"`
	TokenBudget            int `json:"tokenBudget"`
	TailTokenBudget        int `json:"tailTokenBudget"`
	MinKeepLastMessages    int `json:"minKeepLastMessages"`
	MaxSummaryChunkTokens  int `json:"maxSummaryChunkTokens"`
	EstimatedHistoryTokens int `json:"estimatedHistoryTokens"`
	EstimatedTailTokens    int `json:"estimatedTailTokens"`
	TailStartIndex         int `json:"tailStartIndex"`
	TotalMessages          int `json:"totalMessages"`
}

// debugMemorySessionResponse contains high-level memory state for a chat session.
type debugMemorySessionResponse struct {
	Session         any                `json:"session"`
	Summary         string             `json:"summary"`
	SummarizedCount int                `json:"summarizedCount"`
	Messages        []llm.Message      `json:"messages"`
	Plan            memoryPlanResponse `json:"plan"`
}

// debugMemoryEvolvingResponse exposes evolving/ReMem state for observability.
type debugMemoryEvolvingResponse struct {
	Enabled      bool                       `json:"enabled"`
	EnableRAG    bool                       `json:"enableRAG"`
	TotalEntries int                        `json:"totalEntries"`
	TopK         int                        `json:"topK"`
	MaxSize      int                        `json:"maxSize"`
	WindowSize   int                        `json:"windowSize"`
	RecentWindow []*memory.MemoryEntry      `json:"recentWindow"`
	LastQuery    string                     `json:"lastQuery,omitempty"`
	Search       memory.SearchDiagnostics   `json:"search"`
	Retrieved    []memory.ScoredMemoryEntry `json:"retrieved,omitempty"`
}

type debugMemoryExplainResponse struct {
	Enabled      bool                            `json:"enabled"`
	Query        string                          `json:"query,omitempty"`
	UserID       int64                           `json:"userID,omitempty"`
	SessionID    string                          `json:"sessionID,omitempty"`
	Explanations []memory.MemoryScoreExplanation `json:"explanations,omitempty"`
}

type debugMemoryDeleteResponse struct {
	Deleted   int      `json:"deleted"`
	IDs       []string `json:"ids"`
	SessionID string   `json:"sessionID"`
}

// debugMemoryHandler serves observability and maintenance for chat and evolving memory.
// All endpoints are nested under /debug/memory and require authentication when
// auth is enabled.
func (a *app) debugMemoryHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Auth gate if enabled
		if a.cfg.Auth.Enabled {
			if _, ok := auth.CurrentUser(r.Context()); !ok {
				w.Header().Set("WWW-Authenticate", "Bearer realm=\"sio\"")
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}

		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Vary", "Origin")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		basePath := "/debug/memory"
		if strings.HasPrefix(r.URL.Path, "/api/debug/memory") {
			basePath = "/api/debug/memory"
		}

		path := strings.TrimPrefix(r.URL.Path, basePath)
		path = strings.Trim(path, "/")
		if path == "project" {
			a.handleInspectorProject(w, r)
			return
		}
		isEvolvingDelete := r.Method == http.MethodDelete && strings.HasPrefix(path, "evolving/")
		if r.Method != http.MethodGet && !isEvolvingDelete {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if path == "" {
			writeJSON(w, http.StatusOK, map[string]string{
				"sessions": "/debug/memory/sessions",
				"entries":  "/debug/memory/entries",
				"plan":     "/debug/memory/plan",
				"evolving": "/debug/memory/evolving",
				"explain":  "/debug/memory/explain",
			})
			return
		}

		switch {
		case path == "sessions":
			// High-level inventory of chat sessions (id, name, summary length, etc.)
			a.handleDebugMemorySessions(w, r)
		case strings.HasPrefix(path, "sessions/"):
			// Per-session: summary + tail as seen by BuildContext
			a.handleDebugMemorySessionDetail(w, r, strings.TrimPrefix(path, "sessions/"))
		case path == "entries":
			// Flat list of chat messages across a session (with filtering/pagination)
			a.handleDebugMemoryEntries(w, r)
		case path == "plan":
			// Derived memory plan for a session
			a.handleDebugMemoryPlan(w, r)
		case path == "evolving":
			// Evolving memory / ReMem introspection
			a.handleDebugMemoryEvolving(w, r)
		case strings.HasPrefix(path, "evolving/"):
			if r.Method != http.MethodDelete {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			a.handleDebugMemoryEvolvingDelete(w, r, strings.TrimPrefix(path, "evolving/"))
		case path == "explain":
			// Evolving memory score breakdown for a query
			a.handleDebugMemoryExplain(w, r)
		default:
			http.NotFound(w, r)
		}
	}
}

func (a *app) handleDebugMemorySessions(w http.ResponseWriter, r *http.Request) {
	var userID *int64
	if a.cfg.Auth.Enabled {
		uid, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		userID = &uid
	}
	sessions, err := a.chatStore.ListSessions(r.Context(), userID)
	if err != nil {
		log.Error().Err(err).Msg("debug_memory_list_sessions")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	ownerID := systemUserID
	if userID != nil {
		ownerID = *userID
	}
	if lister, ok := a.evolvingCfg.Store.(evolvingMemorySessionStore); ok {
		evolvingSessions, err := lister.ListSessions(r.Context(), ownerID)
		if err != nil {
			log.Error().Err(err).Int64("user_id", ownerID).Msg("debug_memory_list_evolving_sessions")
		} else {
			sessions = mergeDebugMemorySessions(sessions, evolvingSessions)
		}
	}
	writeJSON(w, http.StatusOK, sessions)
}

func mergeDebugMemorySessions(sessions []persistence.ChatSession, evolvingSessionIDs []string) []persistence.ChatSession {
	if len(evolvingSessionIDs) == 0 {
		return sessions
	}

	out := append([]persistence.ChatSession(nil), sessions...)
	seen := make(map[string]struct{}, len(sessions))
	for _, session := range sessions {
		id := strings.TrimSpace(session.ID)
		if id == "" {
			continue
		}
		seen[id] = struct{}{}
	}

	for _, id := range evolvingSessionIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		out = append(out, persistence.ChatSession{ID: id})
		seen[id] = struct{}{}
	}

	return out
}

func (a *app) handleDebugMemorySessionDetail(w http.ResponseWriter, r *http.Request, sessionID string) {
	var userID *int64
	if a.cfg.Auth.Enabled {
		uid, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		userID = &uid
	}

	sess, err := a.chatStore.GetSession(r.Context(), userID, sessionID)
	if err != nil {
		log.Error().Err(err).Str("session", sessionID).Msg("debug_memory_get_session")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	owner := systemUserID
	if userID != nil {
		owner = *userID
	}
	targetProvider, targetModel, targetContextWindowTokens, statusCode, err := a.debugMemoryTargetProvider(r.Context(), owner, sessionID, resolveChatDispatchTarget(r.URL.Query()))
	if err != nil {
		if statusCode == 0 {
			statusCode = http.StatusInternalServerError
		}
		if statusCode >= http.StatusInternalServerError {
			log.Error().Err(err).Str("session", sessionID).Msg("debug_memory_resolve_target")
			http.Error(w, "internal server error", statusCode)
			return
		}
		http.Error(w, err.Error(), statusCode)
		return
	}

	policy := memory.SummaryPolicy{TargetContextWindowTokens: targetContextWindowTokens, PlainTextContextWindowTokens: a.cfg.Summary.PlainTextContextWindowTokens}
	ctxMsgs, _, err := a.chatMemory.BuildContextForProvider(r.Context(), userID, sessionID, targetProvider, targetModel, policy)
	if err != nil {
		log.Error().Err(err).Str("session", sessionID).Msg("debug_memory_build_context")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	// Derive a lightweight plan for this session using token-aware heuristics.
	plan := a.deriveMemoryPlan(sess, ctxMsgs, policy)

	resp := debugMemorySessionResponse{
		Session:         sess,
		Summary:         memory.PlainTextSummary(sess.Summary),
		SummarizedCount: sess.SummarizedCount,
		Messages:        ctxMsgs,
		Plan:            plan,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *app) handleDebugMemoryEntries(w http.ResponseWriter, r *http.Request) {
	var userID *int64
	if a.cfg.Auth.Enabled {
		uid, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		userID = &uid
	}

	q := r.URL.Query()
	sessionID := strings.TrimSpace(q.Get("session_id"))
	limitStr := strings.TrimSpace(q.Get("limit"))
	limit := 0
	if limitStr != "" {
		if v, err := strconv.Atoi(limitStr); err == nil && v > 0 {
			limit = v
		}
	}

	if sessionID == "" {
		http.Error(w, "session_id is required", http.StatusBadRequest)
		return
	}

	msgs, err := a.chatStore.ListMessages(r.Context(), userID, sessionID, limit)
	if err != nil {
		log.Error().Err(err).Str("session", sessionID).Msg("debug_memory_list_messages")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, msgs)
}

func (a *app) handleDebugMemoryPlan(w http.ResponseWriter, r *http.Request) {
	var userID *int64
	if a.cfg.Auth.Enabled {
		uid, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		userID = &uid
	}

	q := r.URL.Query()
	sessionID := strings.TrimSpace(q.Get("session_id"))
	if sessionID == "" {
		http.Error(w, "session_id is required", http.StatusBadRequest)
		return
	}

	sess, err := a.chatStore.GetSession(r.Context(), userID, sessionID)
	if err != nil {
		log.Error().Err(err).Str("session", sessionID).Msg("debug_memory_get_session")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	owner := systemUserID
	if userID != nil {
		owner = *userID
	}
	targetProvider, targetModel, targetContextWindowTokens, statusCode, err := a.debugMemoryTargetProvider(r.Context(), owner, sessionID, resolveChatDispatchTarget(q))
	if err != nil {
		if statusCode == 0 {
			statusCode = http.StatusInternalServerError
		}
		if statusCode >= http.StatusInternalServerError {
			log.Error().Err(err).Str("session", sessionID).Msg("debug_memory_resolve_target")
			http.Error(w, "internal server error", statusCode)
			return
		}
		http.Error(w, err.Error(), statusCode)
		return
	}

	policy := memory.SummaryPolicy{TargetContextWindowTokens: targetContextWindowTokens, PlainTextContextWindowTokens: a.cfg.Summary.PlainTextContextWindowTokens}
	ctxMsgs, _, err := a.chatMemory.BuildContextForProvider(r.Context(), userID, sessionID, targetProvider, targetModel, policy)
	if err != nil {
		log.Error().Err(err).Str("session", sessionID).Msg("debug_memory_build_context")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	plan := a.deriveMemoryPlan(sess, ctxMsgs, policy)
	writeJSON(w, http.StatusOK, plan)
}

func (a *app) debugMemoryTargetProvider(ctx context.Context, owner int64, sessionID string, target chatDispatchTarget) (llm.Provider, string, int, int, error) {
	descriptor, ok := a.describeChatTarget(chatTargetDescribeRequest{
		Target:         target,
		SessionID:      sessionID,
		Owner:          owner,
		MemorySettings: defaultChatMemoryRunSettings(),
	})
	if !ok {
		build := a.chatDeps().BuildOrchestrator(ctx, chatEngineBuildRequest{
			SessionID:      sessionID,
			Owner:          owner,
			MemorySettings: defaultChatMemoryRunSettings(),
		})
		if build.Err != nil {
			statusCode := build.StatusCode
			if statusCode == 0 {
				statusCode = http.StatusInternalServerError
			}
			return nil, "", 0, statusCode, build.Err
		}
		return build.Engine.LLM, build.Engine.Model, build.Engine.ContextWindowTokens, 0, nil
	}

	build := descriptor.Build(ctx)
	if build.Err != nil {
		statusCode := build.StatusCode
		if statusCode == 0 {
			statusCode = http.StatusInternalServerError
		}
		return nil, "", 0, statusCode, build.Err
	}
	return build.Engine.LLM, build.Engine.Model, build.Engine.ContextWindowTokens, 0, nil
}

func (a *app) debugMemoryTargetSupportsCompaction(ctx context.Context, owner int64, sessionID string, target chatDispatchTarget) (bool, int, error) {
	provider, _, _, statusCode, err := a.debugMemoryTargetProvider(ctx, owner, sessionID, target)
	return providerSupportsCompaction(provider), statusCode, err
}

func (a *app) deriveMemoryPlan(_ any, msgs []llm.Message, policy memory.SummaryPolicy) memoryPlanResponse {
	// We approximate the tail as everything except the first summary/system message
	total := len(msgs)
	tailStart := 0
	estTotal := 0
	for _, m := range msgs {
		estTotal += len([]rune(strings.TrimSpace(m.Content)))/4 + 1
	}
	if total > 0 && msgs[0].Role == "system" && strings.Contains(msgs[0].Content, "Conversation summary") {
		tailStart = 1
	}
	estTail := 0
	for _, m := range msgs[tailStart:] {
		estTail += len([]rune(strings.TrimSpace(m.Content)))/4 + 1
	}

	ctxTokens := policy.TargetContextWindowTokens
	if ctxTokens <= 0 {
		ctxTokens = a.chatMemory.ContextWindowTokens()
	}
	if ctxTokens <= 0 {
		ctxTokens = 128_000
	}
	reserveBuffer := a.chatMemory.ReserveBufferTokens()
	if reserveBuffer <= 0 {
		reserveBuffer = 25_000
	}
	reserveBuffer = budget.EffectiveReserve(ctxTokens, reserveBuffer)
	tokenBudget := budget.UsableInput(ctxTokens, reserveBuffer, policy.InputTokenCeiling)
	tailBudget := budget.SummaryTailTokens(tokenBudget, policy.OverheadTokens, estTotal-estTail, policy.PostCompactionPercent)

	return memoryPlanResponse{
		ContextWindowTokens:    ctxTokens,
		ReserveBufferTokens:    reserveBuffer,
		TokenBudget:            tokenBudget,
		TailTokenBudget:        tailBudget,
		MinKeepLastMessages:    a.chatMemory.MinKeepLastMessages(),
		MaxSummaryChunkTokens:  a.chatMemory.MaxSummaryChunkTokens(),
		EstimatedHistoryTokens: estTotal,
		EstimatedTailTokens:    estTail,
		TailStartIndex:         tailStart,
		TotalMessages:          total,
	}
}

func (a *app) handleDebugMemoryEvolving(w http.ResponseWriter, r *http.Request) {
	var userID int64 = systemUserID
	if a.cfg.Auth.Enabled {
		uid, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		userID = uid
	}

	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if sessionID == "" {
		sessionID = "default"
	}
	sessionID = normalizeClientChatSessionID(sessionID)

	em := a.getOrCreateEvolvingMemoryForSession(userID, sessionID)
	if em == nil {
		writeJSON(w, http.StatusOK, debugMemoryEvolvingResponse{Enabled: false})
		return
	}

	entries := em.ExportMemories()
	resp := debugMemoryEvolvingResponse{
		Enabled:      true,
		EnableRAG:    em.RAGEnabled(),
		TotalEntries: len(entries),
		TopK:         em.TopK(),
		MaxSize:      em.MaxSize(),
		WindowSize:   em.WindowSize(),
		RecentWindow: em.GetRecentWindow(),
	}

	q := strings.TrimSpace(r.URL.Query().Get("query"))
	if q != "" {
		resp.LastQuery = q
		if scored, diag, err := em.SearchWithDiagnostics(r.Context(), q); err == nil {
			resp.Retrieved = scored
			resp.Search = diag
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (a *app) handleDebugMemoryEvolvingDelete(w http.ResponseWriter, r *http.Request, entryID string) {
	userID := systemUserID
	if a.cfg.Auth.Enabled {
		uid, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		userID = uid
	}

	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		http.Error(w, "memory id is required", http.StatusBadRequest)
		return
	}

	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if sessionID == "" {
		sessionID = "default"
	}
	sessionID = normalizeClientChatSessionID(sessionID)

	em := a.getOrCreateEvolvingMemoryForSession(userID, sessionID)
	if em == nil {
		http.Error(w, "evolving memory is disabled", http.StatusNotFound)
		return
	}

	found := false
	for _, entry := range em.ExportMemories() {
		if entry != nil && entry.ID == entryID {
			found = true
			break
		}
	}
	if !found {
		log.Warn().Str("memory_id", entryID).Str("session", sessionID).Int64("user_id", userID).Msg("debug_memory_delete_evolving_not_found")
		http.Error(w, "memory not found", http.StatusNotFound)
		return
	}

	log.Info().Str("memory_id", entryID).Str("session", sessionID).Int64("user_id", userID).Msg("debug_memory_delete_evolving_requested")
	if err := em.ApplyEdits(r.Context(), []memory.MemoryEditOp{{
		Type:   "PRUNE",
		IDs:    []string{entryID},
		Reason: "manual delete from memory overview",
	}}); err != nil {
		log.Error().Err(err).Str("memory_id", entryID).Str("session", sessionID).Int64("user_id", userID).Msg("debug_memory_delete_evolving")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	log.Info().Str("memory_id", entryID).Str("session", sessionID).Int64("user_id", userID).Msg("debug_memory_delete_evolving_completed")
	writeJSON(w, http.StatusOK, debugMemoryDeleteResponse{
		Deleted:   1,
		IDs:       []string{entryID},
		SessionID: sessionID,
	})
}

func (a *app) handleDebugMemoryExplain(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("query"))
	if query == "" {
		http.Error(w, "query is required", http.StatusBadRequest)
		return
	}

	userID := systemUserID
	if a.cfg.Auth.Enabled {
		uid, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		userID = uid
	} else if rawUser := strings.TrimSpace(q.Get("user")); rawUser != "" {
		uid, err := strconv.ParseInt(rawUser, 10, 64)
		if err != nil {
			http.Error(w, "user must be an integer", http.StatusBadRequest)
			return
		}
		userID = uid
	}

	sessionID := strings.TrimSpace(q.Get("session"))
	if sessionID == "" {
		sessionID = strings.TrimSpace(q.Get("session_id"))
	}
	if sessionID == "" {
		sessionID = "default"
	}
	sessionID = normalizeClientChatSessionID(sessionID)

	em := a.getOrCreateEvolvingMemoryForSession(userID, sessionID)
	if em == nil {
		writeJSON(w, http.StatusOK, debugMemoryExplainResponse{Enabled: false, Query: query, UserID: userID, SessionID: sessionID})
		return
	}

	explanations, err := em.ExplainSearch(r.Context(), query)
	if err != nil {
		log.Error().Err(err).Str("query", query).Msg("debug_memory_explain_failed")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, debugMemoryExplainResponse{
		Enabled:      true,
		Query:        query,
		UserID:       userID,
		SessionID:    sessionID,
		Explanations: explanations,
	})
}
