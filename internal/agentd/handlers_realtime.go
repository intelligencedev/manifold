package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/realtime"
	"manifold/internal/tools"
	tooldiscovery "manifold/internal/tools/discovery"
)

const (
	maxRealtimeInputBodyBytes  = 4 << 20 // 4 MiB (1s audio + optional JPEG frame)
	maxRealtimeToolOutputBytes = 16 << 10
	realtimeSSEKeepalive       = 15 * time.Second
	realtimeToolTimeout        = 30 * time.Second
)

func (a *app) realtimeManager() *realtime.Manager {
	a.realtimeMu.Lock()
	defer a.realtimeMu.Unlock()
	if a.realtimeMgr != nil {
		return a.realtimeMgr
	}
	reg := newDefaultRealtimeRegistry(a.httpClient)
	a.realtimeMgr = realtime.NewManager(
		reg,
		realtime.WithTranscriptHook(a.persistRealtimeTurn),
		realtime.WithToolExecutor(a.executeRealtimeTool),
	)
	return a.realtimeMgr
}

func (a *app) closeRealtime() {
	a.realtimeMu.Lock()
	mgr := a.realtimeMgr
	a.realtimeToolReg = nil
	a.realtimeMu.Unlock()
	if mgr == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = mgr.CloseAll(ctx)
}

func (a *app) persistRealtimeTurn(chatSessionID, role, text string) {
	if a.chatStore == nil || strings.TrimSpace(chatSessionID) == "" || strings.TrimSpace(text) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	msg := persist.ChatMessage{
		ID:        uuid.NewString(),
		Role:      role,
		Content:   text,
		CreatedAt: time.Now().UTC(),
	}
	preview := strings.TrimSpace(text)
	if len(preview) > 120 {
		preview = preview[:120]
	}
	if err := a.chatStore.AppendMessages(ctx, nil, chatSessionID, []persist.ChatMessage{msg}, preview, "realtime"); err != nil {
		log.Warn().Err(err).Str("chat_session", chatSessionID).Msg("persist_realtime_turn_failed")
	}
}

func (a *app) buildRealtimeToolRegistry(profile config.RealtimeProfile) tools.Registry {
	policy := profile.EffectiveToolPolicy()
	if !profile.FCDuplex || policy == "none" || a.baseToolRegistry == nil {
		return nil
	}
	var allowed []string
	if policy == "allow-list" {
		if len(profile.ToolAllowList) == 0 {
			return nil
		}
		allowed = profile.ToolAllowList
	}
	if profile.ToolSearch {
		index := a.currentTools().index
		if index == nil {
			index = tooldiscovery.NewToolIndex(a.baseToolRegistry.Schemas())
		}
		maxDiscovered := 0
		if a.cfg != nil {
			maxDiscovered = a.cfg.MaxDiscoveredTools
		}
		return tooldiscovery.NewDiscoverableRegistry(a.baseToolRegistry, index, allowed, maxDiscovered)
	}
	return tools.ApplyTopLevelPolicy(a.baseToolRegistry, true, allowed)
}

func registryToRealtimeToolDefs(reg tools.Registry) []realtime.ToolDefinition {
	if reg == nil {
		return nil
	}
	schemas := reg.Schemas()
	defs := make([]realtime.ToolDefinition, 0, len(schemas))
	for _, sc := range schemas {
		defs = append(defs, realtime.ToolDefinition{
			Name:        sc.Name,
			Description: sc.Description,
			Parameters:  sc.Parameters,
		})
	}
	return defs
}

func (a *app) executeRealtimeTool(ctx context.Context, sessionID, _ string, call realtime.Event) realtime.ToolOutput {
	started := time.Now()
	out := realtime.ToolOutput{
		CallID: call.CallID,
		Name:   call.ToolName,
	}
	mgr := a.realtimeManager()
	if _, err := mgr.Get(sessionID); err != nil {
		out.IsError = true
		out.Output = `{"error":"realtime session no longer active"}`
		return out
	}
	a.realtimeMu.Lock()
	reg := a.realtimeToolReg
	a.realtimeMu.Unlock()
	if reg == nil {
		out.IsError = true
		out.Output = fmt.Sprintf(`{"error":"tool %q is not enabled for this realtime session"}`, call.ToolName)
		log.Warn().Str("session_id", sessionID).Str("tool", call.ToolName).Str("call_id", call.CallID).Msg("realtime_tool_rejected")
		return out
	}

	rawArgs := json.RawMessage(strings.TrimSpace(call.ToolArgs))
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage(`{}`)
	}
	log.Info().Str("session_id", sessionID).Str("tool", call.ToolName).Str("call_id", call.CallID).Msg("realtime_tool_call_started")
	toolCtx, cancel := context.WithTimeout(ctx, realtimeToolTimeout)
	defer cancel()
	payload, err := reg.Dispatch(toolCtx, call.ToolName, rawArgs)
	if err != nil {
		out.IsError = true
		out.Output = fmt.Sprintf(`{"error":%q}`, err.Error())
		log.Warn().Err(err).Str("session_id", sessionID).Str("tool", call.ToolName).Str("call_id", call.CallID).Int64("duration_ms", time.Since(started).Milliseconds()).Msg("realtime_tool_call_failed")
		return out
	}
	capped, truncated := capRealtimeToolOutput(payload, maxRealtimeToolOutputBytes)
	out.Output = capped
	log.Info().
		Str("session_id", sessionID).
		Str("tool", call.ToolName).
		Str("call_id", call.CallID).
		Int("raw_bytes", len(payload)).
		Int("output_bytes", len(capped)).
		Bool("truncated", truncated).
		Int64("duration_ms", time.Since(started).Milliseconds()).
		Msg("realtime_tool_call_completed")
	return out
}

// capRealtimeToolOutput keeps tool payloads bounded for full-duplex voice models
// so oversized web fetches or search dumps cannot stall GPU prefill or exhaust
// the realtime KV cache.
func capRealtimeToolOutput(raw []byte, limit int) (string, bool) {
	if limit <= 0 || len(raw) <= limit {
		return string(raw), false
	}
	cut := limit
	for cut > 0 && !utf8.Valid(raw[:cut]) && limit-cut < utf8.UTFMax {
		cut--
	}
	wrapped, err := json.Marshal(map[string]any{
		"truncated":      true,
		"original_bytes": len(raw),
		"content":        string(raw[:cut]),
	})
	if err != nil {
		return string(raw[:cut]), true
	}
	return string(wrapped), true
}

type realtimeSessionOverrides struct {
	DuplexMode                     *string        `json:"duplexMode,omitempty"`
	InputMode                      *string        `json:"inputMode,omitempty"`
	UseTTS                         *bool          `json:"useTts,omitempty"`
	GenerateAudio                  *bool          `json:"generateAudio,omitempty"`
	FCDuplex                       *bool          `json:"fcDuplex,omitempty"`
	SystemPrompt                   *string        `json:"systemPrompt,omitempty"`
	Model                          *string        `json:"model,omitempty"`
	Voice                          *string        `json:"voice,omitempty"`
	ChunkMs                        *int           `json:"chunkMs,omitempty"`
	InitTimeoutSeconds             *int           `json:"initTimeoutSeconds,omitempty"`
	PersistTranscript              *bool          `json:"persistTranscript,omitempty"`
	NonSpokenBudgetsWhileListening []int          `json:"nonSpokenBudgetsWhileListening,omitempty"`
	NonSpokenBudgetsWhileSpeaking  []int          `json:"nonSpokenBudgetsWhileSpeaking,omitempty"`
	ToolPolicy                     *string        `json:"toolPolicy,omitempty"`
	ToolSearch                     *bool          `json:"toolSearch,omitempty"`
	ToolAllowList                  []string       `json:"toolAllowList,omitempty"`
	ExtraParams                    map[string]any `json:"extraParams,omitempty"`
}

func applySessionOverrides(p config.RealtimeProfile, ov *realtimeSessionOverrides) config.RealtimeProfile {
	if ov == nil {
		return p
	}
	if ov.DuplexMode != nil {
		p.DuplexMode = *ov.DuplexMode
	}
	if ov.InputMode != nil {
		p.InputMode = *ov.InputMode
	}
	if ov.UseTTS != nil {
		p.UseTTS = *ov.UseTTS
	}
	if ov.GenerateAudio != nil {
		p.GenerateAudio = *ov.GenerateAudio
	}
	if ov.FCDuplex != nil {
		p.FCDuplex = *ov.FCDuplex
	}
	if ov.SystemPrompt != nil {
		p.SystemPrompt = *ov.SystemPrompt
	}
	if ov.Model != nil {
		p.Model = *ov.Model
	}
	if ov.Voice != nil {
		p.Voice = *ov.Voice
	}
	if ov.ChunkMs != nil {
		p.ChunkMs = *ov.ChunkMs
	}
	if ov.InitTimeoutSeconds != nil {
		p.InitTimeoutSeconds = *ov.InitTimeoutSeconds
	}
	if ov.PersistTranscript != nil {
		v := *ov.PersistTranscript
		p.PersistTranscript = &v
	}
	if len(ov.NonSpokenBudgetsWhileListening) > 0 {
		p.NonSpokenBudgetsWhileListening = append([]int(nil), ov.NonSpokenBudgetsWhileListening...)
	}
	if len(ov.NonSpokenBudgetsWhileSpeaking) > 0 {
		p.NonSpokenBudgetsWhileSpeaking = append([]int(nil), ov.NonSpokenBudgetsWhileSpeaking...)
	}
	if ov.ToolPolicy != nil {
		p.ToolPolicy = *ov.ToolPolicy
	}
	if ov.ToolSearch != nil {
		p.ToolSearch = *ov.ToolSearch
	}
	if ov.ToolAllowList != nil {
		p.ToolAllowList = append([]string(nil), ov.ToolAllowList...)
	}
	if len(ov.ExtraParams) > 0 {
		merged := make(map[string]any, len(p.ExtraParams)+len(ov.ExtraParams))
		for k, v := range p.ExtraParams {
			merged[k] = v
		}
		for k, v := range ov.ExtraParams {
			merged[k] = v
		}
		p.ExtraParams = merged
	}
	return p
}

func (a *app) realtimeSessionsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	mgr := a.realtimeManager()

	switch r.Method {
	case http.MethodGet:
		active := mgr.Active()
		if active == nil {
			writeJSON(w, http.StatusOK, map[string]any{"active": nil})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"active": active.Info()})
		return

	case http.MethodPost:
		var req struct {
			ChatSessionID string                    `json:"chatSessionId,omitempty"`
			ProfileID     string                    `json:"profileId"`
			Overrides     *realtimeSessionOverrides `json:"overrides,omitempty"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF {
			writeError(w, http.StatusBadRequest, errors.New("Invalid realtime session request"))
			return
		}
		cfg := a.realtimeConfig()
		profileID := strings.TrimSpace(req.ProfileID)
		if profileID == "" {
			profileID = cfg.ActiveProfileID
		}
		profile, ok := findRealtimeProfile(cfg, profileID)
		if !ok {
			writeError(w, http.StatusNotFound, errors.New("Realtime profile not found"))
			return
		}
		effective := applySessionOverrides(profile, req.Overrides)
		if err := validateRealtimeProfile(mgr.Registry(), effective); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		key, err := a.resolveRealtimeSecret(r.Context(), r, effective.APIKeySecret)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if mgr.Active() != nil {
			writeError(w, http.StatusConflict, realtime.ErrSessionAlreadyActive)
			return
		}
		sessCfg := profileToSessionConfig(effective, key)
		toolReg := a.buildRealtimeToolRegistry(effective)
		sessCfg.Tools = registryToRealtimeToolDefs(toolReg)

		a.realtimeMu.Lock()
		a.realtimeToolReg = toolReg
		a.realtimeMu.Unlock()

		sess, err := mgr.Start(r.Context(), strings.TrimSpace(req.ChatSessionID), effective.ID, sessCfg, effective.ShouldPersistTranscript())
		if errors.Is(err, realtime.ErrSessionAlreadyActive) {
			writeError(w, http.StatusConflict, err)
			return
		}
		if err != nil {
			a.realtimeMu.Lock()
			a.realtimeToolReg = nil
			a.realtimeMu.Unlock()
			writeError(w, http.StatusBadRequest, err)
			return
		}
		log.Info().
			Str("session_id", sess.Info().SessionID).
			Str("adapter", effective.Adapter).
			Str("tool_policy", effective.EffectiveToolPolicy()).
			Bool("tool_search", effective.ToolSearch).
			Int("tool_count", len(sessCfg.Tools)).
			Msg("realtime_session_started")
		writeJSON(w, http.StatusCreated, sess.Info())
		return

	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (a *app) realtimeSessionDetailHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	rest := strings.TrimPrefix(r.URL.Path, "/api/realtime/sessions/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	sessionID := parts[0]
	action := ""
	if len(parts) == 2 {
		action = parts[1]
	} else if len(parts) > 2 {
		http.NotFound(w, r)
		return
	}

	mgr := a.realtimeManager()

	if action == "" {
		if r.Method != http.MethodDelete {
			w.Header().Set("Allow", "DELETE")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err := mgr.Close(r.Context(), sessionID); err != nil {
			if errors.Is(err, realtime.ErrSessionNotFound) {
				writeJSON(w, http.StatusOK, map[string]any{"closed": true})
				return
			}
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		a.realtimeMu.Lock()
		a.realtimeToolReg = nil
		a.realtimeMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"closed": true})
		return
	}

	sess, err := mgr.Get(sessionID)
	if err != nil {
		writeError(w, http.StatusNotFound, realtime.ErrSessionNotFound)
		return
	}

	switch action {
	case "events":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		a.streamRealtimeEvents(w, r, sess)

	case "input":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var chunk realtime.InputChunk
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRealtimeInputBodyBytes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&chunk); err != nil || dec.Decode(new(any)) != io.EOF {
			writeError(w, http.StatusBadRequest, errors.New("Invalid realtime input chunk"))
			return
		}
		if chunk.AudioB64 == "" && chunk.ImageB64 == "" && strings.TrimSpace(chunk.Text) == "" {
			writeError(w, http.StatusBadRequest, errors.New("Input chunk must include audio, image, or text"))
			return
		}
		if err := sess.Enqueue(chunk, 3); err != nil {
			if errors.Is(err, realtime.ErrSessionClosed) {
				writeError(w, http.StatusGone, err)
				return
			}
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)

	case "interrupt":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err := sess.Interrupt(r.Context()); err != nil && !errors.Is(err, realtime.ErrSessionClosed) {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"interrupted": true})

	default:
		http.NotFound(w, r)
	}
}

func (a *app) streamRealtimeEvents(w http.ResponseWriter, r *http.Request, sess *realtime.ManagedSession) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	keepalive := time.NewTicker(realtimeSSEKeepalive)
	defer keepalive.Stop()

	events := sess.Events()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev, open := <-events:
			if !open {
				return
			}
			if err := writeSpeechFrame(w, flusher, ev); err != nil {
				return
			}
		}
	}
}
