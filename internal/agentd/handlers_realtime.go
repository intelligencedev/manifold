package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	persist "manifold/internal/persistence"
	"manifold/internal/realtime"
)

const (
	maxRealtimeInputBodyBytes = 4 << 20 // 4 MiB (1s audio + optional JPEG frame)
	realtimeSSEKeepalive      = 15 * time.Second
	realtimeToolTimeout       = 30 * time.Second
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

func (a *app) executeRealtimeTool(ctx context.Context, sessionID, _ string, call realtime.Event) realtime.ToolOutput {
	out := realtime.ToolOutput{
		CallID: call.CallID,
		Name:   call.ToolName,
	}
	if a.baseToolRegistry == nil {
		out.IsError = true
		out.Output = `{"error":"tool registry unavailable"}`
		return out
	}
	// Defense in depth: verify the tool is explicitly allowlisted on the active
	// realtime session's profile before dispatching.
	mgr := a.realtimeManager()
	sess, err := mgr.Get(sessionID)
	if err != nil {
		out.IsError = true
		out.Output = `{"error":"realtime session no longer active"}`
		return out
	}
	profile, ok := findRealtimeProfile(a.realtimeConfig(), sess.Info().ProfileID)
	if !ok || !profile.FCDuplex || !slices.Contains(profile.ToolAllowList, call.ToolName) {
		out.IsError = true
		out.Output = fmt.Sprintf(`{"error":"tool %q is not allowlisted for this realtime profile"}`, call.ToolName)
		return out
	}

	rawArgs := json.RawMessage(strings.TrimSpace(call.ToolArgs))
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage(`{}`)
	}
	toolCtx, cancel := context.WithTimeout(ctx, realtimeToolTimeout)
	defer cancel()
	payload, err := a.baseToolRegistry.Dispatch(toolCtx, call.ToolName, rawArgs)
	if err != nil {
		out.IsError = true
		out.Output = fmt.Sprintf(`{"error":%q}`, err.Error())
		return out
	}
	out.Output = string(payload)
	return out
}

func (a *app) buildRealtimeToolDefs(allowList []string) []realtime.ToolDefinition {
	if len(allowList) == 0 || a.baseToolRegistry == nil {
		return nil
	}
	schemas := a.baseToolRegistry.Schemas()
	defs := make([]realtime.ToolDefinition, 0, len(allowList))
	for _, sc := range schemas {
		if !slices.Contains(allowList, sc.Name) {
			continue
		}
		defs = append(defs, realtime.ToolDefinition{
			Name:        sc.Name,
			Description: sc.Description,
			Parameters:  sc.Parameters,
		})
	}
	return defs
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
		sessCfg := profileToSessionConfig(effective, key)
		if effective.FCDuplex && len(effective.ToolAllowList) > 0 {
			sessCfg.Tools = a.buildRealtimeToolDefs(effective.ToolAllowList)
		}

		sess, err := mgr.Start(r.Context(), strings.TrimSpace(req.ChatSessionID), effective.ID, sessCfg, effective.ShouldPersistTranscript())
		if errors.Is(err, realtime.ErrSessionAlreadyActive) {
			writeError(w, http.StatusConflict, err)
			return
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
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
