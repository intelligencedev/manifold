package agentd

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/config"
)

// collectSSEFrames parses "data: {json}\n\n" frames from an SSE body.
func collectSSEFrames(t *testing.T, body string) []map[string]any {
	t.Helper()
	var frames []map[string]any
	sc := bufio.NewScanner(strings.NewReader(body))
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20) // tts_chunk lines can exceed the 64KB default
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		var m map[string]any
		if err := json.Unmarshal([]byte(payload), &m); err != nil {
			t.Fatalf("bad SSE json %q: %v", payload, err)
		}
		frames = append(frames, m)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("SSE scan: %v", err)
	}
	return frames
}

func TestTTSHandlerStreamsSupertonicChunksAsSSE(t *testing.T) {
	pcm := []byte("0123456789abcdef") // stand-in PCM bytes

	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/speech" {
			t.Errorf("unexpected sidecar path %q", r.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["input"] != "hello robot" {
			t.Errorf("input = %v, want 'hello robot'", body["input"])
		}
		if body["response_format"] != "pcm" {
			t.Errorf("response_format = %v, want pcm", body["response_format"])
		}
		w.Header().Set("Content-Type", "audio/pcm")
		w.Header().Set("X-Sample-Rate", "44100")
		w.WriteHeader(http.StatusOK)
		w.Write(pcm[:8])
		w.(http.Flusher).Flush()
		w.Write(pcm[8:])
	}))
	defer sidecar.Close()

	a := &app{
		cfg:        &config.Config{TTS: config.TTSConfig{BaseURL: sidecar.URL + "/v1", Engine: "supertonic"}},
		httpClient: sidecar.Client(),
	}

	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hello robot","voice":"M1"}`))
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type = %q, want text/event-stream", ct)
	}

	frames := collectSSEFrames(t, rec.Body.String())
	var audio []byte
	sawDone := false
	for _, f := range frames {
		switch f["type"] {
		case "tts_chunk":
			b64, _ := f["b64"].(string)
			dec, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				t.Fatalf("bad b64 in chunk: %v", err)
			}
			audio = append(audio, dec...)
			if rate, ok := f["rate"].(float64); !ok || int(rate) != 44100 {
				t.Errorf("chunk rate = %v, want 44100", f["rate"])
			}
		case "done":
			sawDone = true
		}
	}
	if string(audio) != string(pcm) {
		t.Errorf("reassembled audio = %q, want %q", audio, pcm)
	}
	if !sawDone {
		t.Errorf("missing terminal done frame")
	}
}

func TestTTSHandlerRejectsNonPost(t *testing.T) {
	a := &app{cfg: &config.Config{}, httpClient: http.DefaultClient}
	req := httptest.NewRequest(http.MethodGet, "/tts", nil)
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestTTSHandlerErrorsWhenNotConfigured(t *testing.T) {
	a := &app{cfg: &config.Config{TTS: config.TTSConfig{}}, httpClient: http.DefaultClient}
	req := httptest.NewRequest(http.MethodPost, "/tts", strings.NewReader(`{"text":"hi"}`))
	rec := httptest.NewRecorder()
	a.ttsHandler()(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestTTSSettingsSaveReadAndSynthesize(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	path := filepath.Join(dir, "config.yaml")
	t.Setenv("MANIFOLD_CONFIG", path)
	t.Setenv("MANIFOLD_CONFIG_PATH", path)
	if err := os.WriteFile(path, []byte("tts:\n  engine: born\n  extraParams:\n    old: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	a := ttsTestApp(&cfg)
	speech := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		if p["voice"] != "pilot-voice" || p["model"] != "pilot-model" || p["seed"] != float64(41) || p["old"] != nil {
			t.Errorf("unexpected speech payload %v", p)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write([]byte{1, 0})
	}))
	defer speech.Close()
	patch := `{"configPatch":{"tts":{"engine":"openai","model":"pilot-model","voice":"pilot-voice","baseURL":"` + speech.URL + `","streamChunking":"message","defaultEnabled":true,"extraParams":{"seed":41}}}}`
	for _, method := range []string{http.MethodPatch, http.MethodGet} {
		rec := httptest.NewRecorder()
		a.agentdConfigHandler()(rec, httptest.NewRequest(method, "/api/config/agentd", strings.NewReader(patch)))
		var settings struct {
			ServerConfig *struct{ TTS config.TTSConfig } `json:"serverConfig"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &settings) != nil || settings.ServerConfig == nil || settings.ServerConfig.TTS.Voice != "pilot-voice" || rec.Header().Get("X-Needs-Restart") != "" {
			t.Fatalf("%s did not return active saved speech settings (status %d, restart %q)", method, rec.Code, rec.Header().Get("X-Needs-Restart"))
		}
	}
	rec := httptest.NewRecorder()
	a.ttsSettingsHandler()(rec, httptest.NewRequest("GET", "/tts/settings", nil))
	if !strings.Contains(rec.Body.String(), `"defaultEnabled":true`) || !strings.Contains(rec.Body.String(), `"streamChunking":"message"`) {
		t.Fatal(rec.Body.String())
	}
	rec = httptest.NewRecorder()
	a.ttsHandler()(rec, httptest.NewRequest("POST", "/tts", strings.NewReader(`{"text":"hello"}`)))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"done"`) {
		t.Fatalf("speech: %d %s", rec.Code, rec.Body.String())
	}
	reloaded, err := config.Load()
	if err != nil || reloaded.TTS.Voice != "pilot-voice" {
		t.Fatalf("saved voice %q, err %v", reloaded.TTS.Voice, err)
	}
}
