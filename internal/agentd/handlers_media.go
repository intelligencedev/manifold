package agentd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	agentpkg "manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/auth"
	"manifold/internal/config"
	llmpkg "manifold/internal/llm"
	anthropicllm "manifold/internal/llm/anthropic"
	googlellm "manifold/internal/llm/google"
	openaillm "manifold/internal/llm/openai"
	persist "manifold/internal/persistence"
	"manifold/internal/specialists"
)

type visionClientSelection struct {
	Provider  string
	Model     string
	OpenAI    *openaillm.Client
	Anthropic *anthropicllm.Client
	Google    *googlellm.Client
}

func (v visionClientSelection) provider() llmpkg.Provider {
	switch {
	case v.OpenAI != nil:
		return v.OpenAI
	case v.Anthropic != nil:
		return v.Anthropic
	case v.Google != nil:
		return v.Google
	default:
		return nil
	}
}

type visionImageAttachment struct {
	mime string
	b64  string
}

type visionJSONImage struct {
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
	Data     string `json:"data"`
}

type visionJSONRequest struct {
	ChromeOnly bool              `json:"chrome_only,omitempty"`
	Prompt     string            `json:"prompt"`
	SessionID  string            `json:"session_id"`
	Images     []visionJSONImage `json:"images"`
}

type visionRequest struct {
	UserID        *int64
	Prompt        string
	SessionID     string
	Files         []*multipart.FileHeader
	Specialist    string
	Team          string
	Owner         int64
	Client        visionClientSelection
	History       []llmpkg.Message
	Images        []visionImageAttachment
	LLMMessages   []llmpkg.Message
	AcceptsStream bool
}

func (a *app) agentVisionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		visionReq, ok := a.prepareVisionRequest(w, r)
		if !ok {
			return
		}
		if a.writeMockVisionResponseIfNeeded(w, r, visionReq) {
			return
		}

		ctx, cancel, vDur := withMaybeTimeout(r.Context(), a.cfg.AgentRunTimeoutSeconds)
		defer cancel()
		if vDur > 0 {
			log.Debug().Dur("timeout", vDur).Str("endpoint", "/agent/vision").Msg("using configured agent timeout")
		} else {
			log.Debug().Str("endpoint", "/agent/vision").Msg("no timeout configured; running until completion")
		}

		vrun := a.runs.create("[vision] " + visionReq.Prompt)
		out, callErr := callVisionProvider(ctx, visionReq)
		if callErr != nil {
			log.Error().Err(callErr).Msg("vision chat error")
			http.Error(w, "internal server error", http.StatusInternalServerError)
			a.runs.updateStatus(vrun.ID, "failed", 0)
			return
		}

		a.writeVisionResponse(w, r, visionReq, out.Content, vrun.ID)
	}
}

func (a *app) prepareVisionRequest(w http.ResponseWriter, r *http.Request) (visionRequest, bool) {
	userID, ok := a.resolveVisionUser(w, r)
	if !ok {
		return visionRequest{}, false
	}
	prompt, sessionID, files, images, ok := a.parseVisionForm(w, r, userID)
	if !ok {
		return visionRequest{}, false
	}
	req := visionRequest{
		UserID:        userID,
		Prompt:        prompt,
		SessionID:     sessionID,
		Files:         files,
		Images:        images,
		Specialist:    strings.TrimSpace(r.URL.Query().Get("specialist")),
		Team:          visionTeamName(r),
		AcceptsStream: r.Header.Get("Accept") == "text/event-stream",
	}
	req.Owner = systemUserID
	if userID != nil {
		req.Owner = *userID
	}
	return a.prepareVisionClientData(w, r, req)
}

func (a *app) resolveVisionUser(w http.ResponseWriter, r *http.Request) (*int64, bool) {
	if !a.cfg.Auth.Enabled {
		return nil, true
	}
	u, ok := auth.CurrentUser(r.Context())
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer realm=\"sio\"")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	id, _, err := resolveChatAccess(r.Context(), a.authStore, u)
	if err != nil {
		log.Error().Err(err).Msg("resolve_chat_access")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return nil, false
	}
	return id, true
}

func (a *app) parseVisionForm(w http.ResponseWriter, r *http.Request, userID *int64) (string, string, []*multipart.FileHeader, []visionImageAttachment, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return "", "", nil, nil, false
	}
	contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		http.Error(w, "bad content type", http.StatusBadRequest)
		return "", "", nil, nil, false
	}
	if mediaType == "application/json" {
		prompt, sessionID, images, ok := readVisionJSONRequest(w, r)
		if !ok || !a.ensureVisionChatSession(w, r, userID, sessionID) {
			return "", "", nil, nil, false
		}
		return prompt, sessionID, nil, images, true
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return "", "", nil, nil, false
	}
	prompt := strings.TrimSpace(r.FormValue("prompt"))
	if prompt == "" {
		http.Error(w, "prompt required", http.StatusBadRequest)
		return "", "", nil, nil, false
	}
	sessionID := normalizeClientChatSessionID(strings.TrimSpace(r.FormValue("session_id")))
	if !a.ensureVisionChatSession(w, r, userID, sessionID) {
		return "", "", nil, nil, false
	}
	files := visionImageFiles(r.MultipartForm)
	if len(files) == 0 {
		http.Error(w, "no images provided", http.StatusBadRequest)
		return "", "", nil, nil, false
	}
	return prompt, sessionID, files, nil, true
}

func readVisionJSONRequest(w http.ResponseWriter, r *http.Request) (string, string, []visionImageAttachment, bool) {
	var payload visionJSONRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&payload); err != nil {
		http.Error(w, "bad json body", http.StatusBadRequest)
		return "", "", nil, false
	}
	if chromeOnly(chatRunRequest{ChromeOnly: payload.ChromeOnly, Prompt: payload.Prompt}) {
		http.Error(w, "Chrome-only research cannot include images", http.StatusBadRequest)
		return "", "", nil, false
	}
	prompt := strings.TrimSpace(payload.Prompt)
	if prompt == "" {
		http.Error(w, "prompt required", http.StatusBadRequest)
		return "", "", nil, false
	}
	if len(payload.Images) == 0 {
		http.Error(w, "no images provided", http.StatusBadRequest)
		return "", "", nil, false
	}
	images := make([]visionImageAttachment, 0, len(payload.Images))
	for _, image := range payload.Images {
		encoded := strings.TrimSpace(image.Data)
		if idx := strings.Index(encoded, ","); strings.HasPrefix(encoded, "data:") && idx > 0 {
			encoded = encoded[idx+1:]
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			http.Error(w, "bad image encoding", http.StatusBadRequest)
			return "", "", nil, false
		}
		attachment, ok := visionImageFromBytes(w, data)
		if !ok {
			return "", "", nil, false
		}
		images = append(images, attachment)
	}
	return prompt, normalizeClientChatSessionID(strings.TrimSpace(payload.SessionID)), images, true
}

func (a *app) ensureVisionChatSession(w http.ResponseWriter, r *http.Request, userID *int64, sessionID string) bool {
	if _, err := ensureChatSession(r.Context(), a.chatStore, userID, sessionID); err != nil {
		if errors.Is(err, persist.ErrForbidden) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return false
		}
		log.Error().Err(err).Str("session", sessionID).Msg("ensure_chat_session")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return false
	}
	return true
}

func visionImageFiles(form *multipart.Form) []*multipart.FileHeader {
	var files []*multipart.FileHeader
	if form == nil {
		return files
	}
	files = append(files, form.File["images"]...)
	files = append(files, form.File["image"]...)
	return files
}

func visionTeamName(r *http.Request) string {
	teamName := strings.TrimSpace(r.URL.Query().Get("team"))
	if teamName == "" {
		teamName = strings.TrimSpace(r.URL.Query().Get("group"))
	}
	return teamName
}

func (a *app) prepareVisionClientData(w http.ResponseWriter, r *http.Request, req visionRequest) (visionRequest, bool) {
	visionSel, statusCode, err := a.resolveVisionClientAndModel(r.Context(), req.Owner, req.Specialist, req.Team)
	if err != nil {
		http.Error(w, err.Error(), statusCode)
		return req, false
	}
	if strings.TrimSpace(visionSel.Model) == "" {
		visionSel.Model = strings.TrimSpace(a.cfg.LLMClient.OpenAI.Model)
	}
	req.Client = visionSel
	if a.isMockVisionRequest(req) {
		return req, true
	}
	history, ok := a.loadVisionHistory(w, r, req)
	if !ok {
		return req, false
	}
	if len(req.Images) == 0 {
		images, ok := readVisionImages(w, req.Files)
		if !ok {
			return req, false
		}
		req.Images = images
	}
	req.History = history
	req.LLMMessages = agentpkg.BuildInitialLLMMessages("", req.Prompt, history)
	return req, true
}

func (a *app) loadVisionHistory(w http.ResponseWriter, r *http.Request, req visionRequest) ([]llmpkg.Message, bool) {
	history, _, err := a.chatMemory.BuildContextForProvider(r.Context(), req.UserID, req.SessionID, req.Client.provider(), req.Client.Model, memory.SummaryPolicy{
		TargetContextWindowTokens:    a.chatSummaryContextSize(0, req.Client.Model),
		PlainTextContextWindowTokens: a.cfg.Summary.PlainTextContextWindowTokens,
		InputTokenCeiling:            a.cfg.Summary.InputTokenCeiling,
		PostCompactionPercent:        a.cfg.Summary.PostCompactionPercent,
	})
	if err != nil {
		if errors.Is(err, persist.ErrForbidden) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return nil, false
		}
		log.Error().Err(err).Str("session", req.SessionID).Msg("load_chat_history")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return nil, false
	}
	return history, true
}

func readVisionImages(w http.ResponseWriter, files []*multipart.FileHeader) ([]visionImageAttachment, bool) {
	atts := make([]visionImageAttachment, 0, len(files))
	for _, fh := range files {
		att, ok := readVisionImage(w, fh)
		if !ok {
			return nil, false
		}
		atts = append(atts, att)
	}
	return atts, true
}

func readVisionImage(w http.ResponseWriter, fh *multipart.FileHeader) (visionImageAttachment, bool) {
	f, err := fh.Open()
	if err != nil {
		http.Error(w, "file open", http.StatusBadRequest)
		return visionImageAttachment{}, false
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		http.Error(w, "file read", http.StatusBadRequest)
		return visionImageAttachment{}, false
	}
	return visionImageFromBytes(w, data)
}

func visionImageFromBytes(w http.ResponseWriter, data []byte) (visionImageAttachment, bool) {
	mt := http.DetectContentType(data)
	if mt != "image/png" && mt != "image/jpeg" && mt != "image/jpg" && mt != "image/webp" {
		http.Error(w, "unsupported image type", http.StatusBadRequest)
		return visionImageAttachment{}, false
	}
	if mt == "image/jpg" {
		mt = "image/jpeg"
	}
	return visionImageAttachment{mime: mt, b64: base64.StdEncoding.EncodeToString(data)}, true
}

func (a *app) isMockVisionRequest(req visionRequest) bool {
	return !a.singleUser && req.Specialist == "" && req.Team == "" && strings.EqualFold(req.Client.Provider, "openai") && a.cfg.LLMClient.OpenAI.APIKey == ""
}

func (a *app) writeMockVisionResponseIfNeeded(w http.ResponseWriter, r *http.Request, req visionRequest) bool {
	if !a.isMockVisionRequest(req) {
		return false
	}
	vrun := a.runs.create("[vision] " + req.Prompt)
	if req.AcceptsStream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		fl, _ := w.(http.Flusher)
		if b, err := json.Marshal("(dev) mock vision response: " + req.Prompt); err == nil {
			fmt.Fprintf(w, "event: final\ndata: %s\n\n", b)
		} else {
			fmt.Fprintf(w, "event: final\ndata: %q\n\n", "(dev) mock vision response")
		}
		fl.Flush()
		a.runs.updateStatus(vrun.ID, "completed", 0)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"result": "(dev) mock vision response: " + req.Prompt})
	a.runs.updateStatus(vrun.ID, "completed", 0)
	return true
}

func callVisionProvider(ctx context.Context, req visionRequest) (llmpkg.Message, error) {
	switch {
	case req.Client.OpenAI != nil:
		return req.Client.OpenAI.ChatWithImageAttachments(ctx, req.LLMMessages, openAIVisionImages(req.Images), nil, req.Client.Model)
	case req.Client.Anthropic != nil:
		return req.Client.Anthropic.ChatWithImageAttachments(ctx, req.LLMMessages, anthropicVisionImages(req.Images), nil, req.Client.Model)
	case req.Client.Google != nil:
		return req.Client.Google.ChatWithImageAttachments(ctx, req.LLMMessages, googleVisionImages(req.Images), nil, req.Client.Model)
	default:
		return llmpkg.Message{}, errors.New("vision provider unavailable")
	}
}

func openAIVisionImages(atts []visionImageAttachment) []openaillm.ImageAttachment {
	images := make([]openaillm.ImageAttachment, 0, len(atts))
	for _, att := range atts {
		images = append(images, openaillm.ImageAttachment{MimeType: att.mime, Base64Data: att.b64})
	}
	return images
}

func anthropicVisionImages(atts []visionImageAttachment) []anthropicllm.ImageAttachment {
	images := make([]anthropicllm.ImageAttachment, 0, len(atts))
	for _, att := range atts {
		images = append(images, anthropicllm.ImageAttachment{MimeType: att.mime, Base64Data: att.b64})
	}
	return images
}

func googleVisionImages(atts []visionImageAttachment) []googlellm.ImageAttachment {
	images := make([]googlellm.ImageAttachment, 0, len(atts))
	for _, att := range atts {
		images = append(images, googlellm.ImageAttachment{MimeType: att.mime, Base64Data: att.b64})
	}
	return images
}

func (a *app) writeVisionResponse(w http.ResponseWriter, r *http.Request, req visionRequest, content string, runID string) {
	if req.AcceptsStream {
		if writeVisionStreamResponse(w, content) {
			a.runs.updateStatus(runID, "completed", 0)
			a.storeVisionTurn(r, req, content, "store_chat_turn_vision_stream")
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"result": content})
	a.runs.updateStatus(runID, "completed", 0)
	a.storeVisionTurn(r, req, content, "store_chat_turn_vision")
}

func writeVisionStreamResponse(w http.ResponseWriter, content string) bool {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return false
	}
	payload := map[string]string{"type": "final", "data": content}
	b, _ := json.Marshal(payload)
	fmt.Fprintf(w, "data: %s\n\n", b)
	fl.Flush()
	return true
}

func (a *app) storeVisionTurn(r *http.Request, req visionRequest, content, logMessage string) {
	if err := storeChatTurn(r.Context(), a.chatStore, chatTurnRecord{
		UserID:           req.UserID,
		SessionID:        req.SessionID,
		UserContent:      req.Prompt,
		AssistantContent: content,
		Model:            req.Client.Model,
	}); err != nil {
		log.Error().Err(err).Str("session", req.SessionID).Msg(logMessage)
	}
}

func (a *app) resolveVisionClientAndModel(ctx context.Context, owner int64, specialistName, teamName string) (visionClientSelection, int, error) {
	unsupportedErr := errors.New("vision requires an OpenAI-compatible, Anthropic, or Google provider")
	if teamName != "" {
		return a.resolveTeamVision(ctx, owner, teamName, unsupportedErr)
	}
	if specialistName != "" && !strings.EqualFold(specialistName, specialists.OrchestratorName) {
		return a.resolveSpecialistVision(ctx, owner, specialistName, unsupportedErr)
	}
	return a.resolveOrchestratorVision(ctx, owner, unsupportedErr)
}

func (a *app) resolveTeamVision(ctx context.Context, owner int64, teamName string, unsupportedErr error) (visionClientSelection, int, error) {
	if a.teamStore == nil {
		return visionClientSelection{}, http.StatusInternalServerError, errors.New("teams unavailable")
	}
	team, ok, err := a.teamStore.GetByName(ctx, owner, teamName)
	if err != nil {
		return visionClientSelection{}, http.StatusInternalServerError, errors.New("failed to load team")
	}
	if !ok {
		return visionClientSelection{}, http.StatusNotFound, errors.New("team not found")
	}
	orchestrator, statusCode, err := a.resolveTeamOrchestratorSpecialist(ctx, owner, team)
	if err != nil {
		return visionClientSelection{}, statusCode, err
	}
	return a.resolveSpecialistVision(ctx, owner, orchestrator.Name, unsupportedErr)
}

func (a *app) resolveSpecialistVision(ctx context.Context, owner int64, specialistName string, unsupportedErr error) (visionClientSelection, int, error) {
	reg, err := a.specialistsRegistryForUser(ctx, owner)
	if err != nil {
		return visionClientSelection{}, http.StatusInternalServerError, errors.New("specialist registry unavailable")
	}
	sp, ok := reg.Get(specialistName)
	if !ok || sp == nil {
		return visionClientSelection{}, http.StatusNotFound, errors.New("specialist not found")
	}
	switch client := sp.Provider().(type) {
	case *openaillm.Client:
		return visionClientSelection{Provider: "openai", Model: strings.TrimSpace(sp.Model), OpenAI: client}, 0, nil
	case *anthropicllm.Client:
		return visionClientSelection{Provider: "anthropic", Model: strings.TrimSpace(sp.Model), Anthropic: client}, 0, nil
	case *googlellm.Client:
		return visionClientSelection{Provider: "google", Model: strings.TrimSpace(sp.Model), Google: client}, 0, nil
	default:
		return visionClientSelection{}, http.StatusBadRequest, unsupportedErr
	}
}

func (a *app) resolveOrchestratorVision(ctx context.Context, owner int64, unsupportedErr error) (visionClientSelection, int, error) {
	llmCfg := a.cfg.LLMClient
	provider := strings.ToLower(strings.TrimSpace(llmCfg.Provider))
	if provider == "" {
		provider = "openai"
	}
	if !a.profileOwnsPrimary() && a.specStore != nil {
		if orch, ok, _ := a.specStore.GetByName(ctx, owner, specialists.OrchestratorName); ok {
			orch = a.resolveSpecialistAPIKey(ctx, owner, orch)
			var resolved string
			llmCfg, resolved = specialists.ApplyLLMClientOverride(llmCfg, orch)
			if strings.TrimSpace(resolved) != "" {
				provider = strings.ToLower(strings.TrimSpace(resolved))
			}
		}
	}
	return a.visionFromConfig(llmCfg, provider, "", "orchestrator not configured", unsupportedErr)
}

func (a *app) visionFromConfig(llmCfg config.LLMClientConfig, provider, modelOverride, googleConfigErr string, unsupportedErr error) (visionClientSelection, int, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		provider = strings.ToLower(strings.TrimSpace(llmCfg.Provider))
	}
	switch config.ProviderBackend(provider) {
	case "anthropic":
		return visionClientSelection{Provider: "anthropic", Model: visionModel(modelOverride, llmCfg.Anthropic.Model), Anthropic: anthropicllm.New(llmCfg.Anthropic, a.httpClient)}, 0, nil
	case "google":
		client, err := googlellm.New(llmCfg.Google, a.httpClient)
		if err != nil {
			return visionClientSelection{}, http.StatusInternalServerError, errors.New(googleConfigErr)
		}
		return visionClientSelection{Provider: "google", Model: visionModel(modelOverride, llmCfg.Google.Model), Google: client}, 0, nil
	default:
		return visionClientSelection{Provider: "openai", Model: visionModel(modelOverride, llmCfg.OpenAI.Model), OpenAI: openaillm.New(llmCfg.OpenAI, a.httpClient)}, 0, nil
	}
}

func visionModel(override, fallback string) string {
	model := strings.TrimSpace(override)
	if model != "" {
		return model
	}
	return strings.TrimSpace(fallback)
}

var speechAudioName = regexp.MustCompile(`^tmp/tts_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.wav$`)

func (a *app) audioServeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Serve only the WAV names the speech tool creates. Any other path,
		// including traversal, is not audio this app produced.
		filename := strings.TrimPrefix(r.URL.Path, "/audio/")
		if !speechAudioName.MatchString(filename) {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filename)
	}
}

func (a *app) sttHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		userID, ok := a.sttUserID(w, r)
		if !ok {
			return
		}
		data, ok := readSTTAudio(w, r)
		if !ok {
			return
		}
		// In-process pure-Go engine: no proxy.
		speech := a.transcriptionConfig()
		if strings.EqualFold(strings.TrimSpace(speech.Engine), "moonshine") {
			a.sttMoonshineResponse(w, r, data, speech)
			return
		}
		reqURL, model, apiKey := a.sttEndpoint(r, userID, speech)
		if reqURL == "" {
			http.Error(w, "Select a transcription provider and check its credential in Settings.", 503)
			return
		}
		body, contentType, ok := buildSTTRequestBody(w, data, model)
		if !ok {
			return
		}
		a.sendSTTRequest(w, r, reqURL, apiKey, body, contentType)
	}
}

func (a *app) sttUserID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if !a.cfg.Auth.Enabled {
		return 0, true
	}
	u, ok := auth.CurrentUser(r.Context())
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer realm=\"sio\"")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return 0, false
	}
	id, _, err := resolveChatAccess(r.Context(), a.authStore, u)
	if err != nil {
		log.Error().Err(err).Msg("stt_resolve_chat_access")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return 0, false
	}
	if id == nil {
		return 0, true
	}
	return *id, true
}

// readSTTAudio accepts base64 audio in a JSON body, a multipart upload with an
// "audio" part, or a raw audio body.
//
// The JSON path exists for the desktop app. Its webview hands requests to the
// asset server through a custom URL scheme, and WebKit only passes a request's
// HTTPBody there — binary bodies (Blob, FormData, ArrayBuffer) travel as a body
// stream that a custom scheme handler never receives, so they arrive empty and
// every recording was rejected. A base64 string survives because it is an
// ordinary text body, the same shape as the JSON requests that already work.
//
// Every rejection is logged. These paths previously returned 400 silently, which
// made a broken microphone indistinguishable from a broken transcription
// backend: the log showed nothing at all.
func readSTTAudio(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil && contentType != "" {
		log.Warn().Err(err).Str("content_type", contentType).Msg("stt_bad_content_type")
		http.Error(w, "bad content type", http.StatusBadRequest)
		return nil, false
	}

	switch {
	case mediaType == "application/json":
		return readSTTJSONAudio(w, r)
	case strings.HasPrefix(mediaType, "multipart/"):
		return readSTTMultipartAudio(w, r)
	default:
		return readSTTRawAudio(w, r, mediaType)
	}
}

func readSTTJSONAudio(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	var payload struct {
		Audio string `json:"audio"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&payload); err != nil {
		log.Warn().Err(err).Int64("content_length", r.ContentLength).Msg("stt_json_decode_failed")
		http.Error(w, "bad json body", http.StatusBadRequest)
		return nil, false
	}
	encoded := strings.TrimSpace(payload.Audio)
	if encoded == "" {
		log.Warn().Msg("stt_empty_audio")
		http.Error(w, "empty audio", http.StatusBadRequest)
		return nil, false
	}
	// Tolerate a data: URL prefix so callers can pass a FileReader result as-is.
	if idx := strings.Index(encoded, ","); strings.HasPrefix(encoded, "data:") && idx > 0 {
		encoded = encoded[idx+1:]
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		log.Warn().Err(err).Int("encoded_len", len(encoded)).Msg("stt_base64_decode_failed")
		http.Error(w, "bad audio encoding", http.StatusBadRequest)
		return nil, false
	}
	if len(data) == 0 {
		log.Warn().Msg("stt_empty_audio")
		http.Error(w, "empty audio", http.StatusBadRequest)
		return nil, false
	}
	return data, true
}

func readSTTMultipartAudio(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		log.Warn().Err(err).Int64("content_length", r.ContentLength).Msg("stt_multipart_parse_failed")
		http.Error(w, "bad form", http.StatusBadRequest)
		return nil, false
	}
	defer r.MultipartForm.RemoveAll()
	file, header, err := r.FormFile("audio")
	if err != nil {
		log.Warn().Err(err).Msg("stt_multipart_missing_audio_part")
		http.Error(w, "missing audio", http.StatusBadRequest)
		return nil, false
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		log.Error().Err(err).Msg("stt_multipart_read_failed")
		http.Error(w, "read error", http.StatusInternalServerError)
		return nil, false
	}
	if len(data) == 0 {
		log.Warn().Str("filename", header.Filename).Msg("stt_empty_audio")
		http.Error(w, "empty audio", http.StatusBadRequest)
		return nil, false
	}
	return data, true
}

func readSTTRawAudio(w http.ResponseWriter, r *http.Request, mediaType string) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
	if err != nil {
		log.Warn().Err(err).Str("media_type", mediaType).Msg("stt_raw_read_failed")
		http.Error(w, "read error", http.StatusBadRequest)
		return nil, false
	}
	if len(data) == 0 {
		log.Warn().Str("media_type", mediaType).Int64("content_length", r.ContentLength).Msg("stt_empty_audio")
		http.Error(w, "empty audio", http.StatusBadRequest)
		return nil, false
	}
	return data, true
}

func (a *app) sttEndpoint(r *http.Request, userID int64, cfg config.STTConfig) (string, string, string) {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "gpt-4o-mini-transcribe"
	}
	base := strings.TrimSpace(cfg.BaseURL)
	var key string
	if base == "" {
		orch := a.orchestratorSpecialist(r.Context(), userID)
		base, key = strings.TrimSpace(orch.BaseURL), orch.APIKey
		if base == "" || key == "" || cfg.APIKeySecret != "" {
			return "", "", ""
		}
	} else if name := strings.TrimSpace(cfg.APIKeySecret); name != "" {
		key = a.resolveTTSAPIKey(r.Context(), userID, name)
		if key == "" {
			return "", "", ""
		}
	}
	if validateSetupEndpoint(config.ProviderDefault{}, base, key) != nil {
		return "", "", ""
	}
	base = strings.TrimRight(strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1"), "/")
	return base + "/v1/audio/transcriptions", model, key
}

func buildSTTRequestBody(w http.ResponseWriter, data []byte, model string) (*bytes.Buffer, string, bool) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "prompt.wav")
	if err != nil {
		http.Error(w, "form error", http.StatusInternalServerError)
		return nil, "", false
	}
	if _, err := fw.Write(data); err != nil {
		http.Error(w, "form error", http.StatusInternalServerError)
		return nil, "", false
	}
	if err := mw.WriteField("model", model); err != nil {
		http.Error(w, "form error", http.StatusInternalServerError)
		return nil, "", false
	}
	if err := mw.WriteField("response_format", "json"); err != nil {
		http.Error(w, "form error", http.StatusInternalServerError)
		return nil, "", false
	}
	if err := mw.Close(); err != nil {
		http.Error(w, "form error", http.StatusInternalServerError)
		return nil, "", false
	}
	return &buf, mw.FormDataContentType(), true
}

func (a *app) sendSTTRequest(w http.ResponseWriter, r *http.Request, reqURL, apiKey string, body *bytes.Buffer, contentType string) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	started := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, body)
	if err != nil {
		http.Error(w, "request error", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", contentType)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := a.speechRequest(req)
	if err != nil {
		log.Warn().Dur("elapsed", time.Since(started)).Msg("stt_request_failed")
		http.Error(w, "stt request failed", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		log.Warn().Int("status", resp.StatusCode).Dur("elapsed", time.Since(started)).Msg("stt_request_error")
		http.Error(w, "Transcription provider rejected the request.", 502)
		return
	}
	var out struct {
		Text *string `json:"text"`
	}
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &out) != nil || out.Text == nil {
		http.Error(w, "Invalid transcription response.", 502)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": strings.TrimSpace(*out.Text)})
}
