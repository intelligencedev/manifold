package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCompleteStructuredMultimodalAndNoTools(t *testing.T) {
	t.Parallel()
	var raw map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &raw)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"action\":\"observe\"}"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer srv.Close()

	temp := 0.0
	resp, err := OpenAICompat{BaseURL: srv.URL, DefaultModel: "vlm"}.CompleteStructured(t.Context(), StructuredRequest{
		Messages: []MultimodalMessage{
			{Role: "system", Text: "no tools"},
			{Role: "user", Parts: []ContentPart{TextPart("look"), PNGImagePart([]byte{1, 2, 3}, "low")}},
		},
		ResponseFormat: &ResponseFormat{
			Type: "json_schema",
			JSONSchema: &JSONSchemaFormat{
				Name:   "action",
				Strict: true,
				Schema: map[string]any{"type": "object"},
			},
		},
		MaxTokens:   64,
		Temperature: &temp,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != `{"action":"observe"}` || resp.Usage.InputTokens != 10 || resp.Usage.OutputTokens != 5 {
		t.Fatalf("resp = %#v", resp)
	}
	if _, hasTools := raw["tools"]; hasTools {
		t.Fatalf("structured inner request must not contain tools: %#v", raw)
	}
	msgs := raw["messages"].([]any)
	if _, ok := msgs[0].(map[string]any)["content"].(string); !ok {
		t.Fatalf("system message should remain string content: %#v", msgs[0])
	}
	parts, ok := msgs[1].(map[string]any)["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("user message should encode parts array: %#v", msgs[1])
	}
}

func TestEgressPolicyValidation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	for _, localURL := range []string{
		"http://127.0.0.1:11434/v1",
		"http://[::1]:8080/v1",
		"http://localhost:8000/v1",
	} {
		_, local, err := ValidateEndpoint(localURL, nil, "local-model", "sess1", []DataClass{DataClassAXText}, now)
		if err != nil || !local {
			t.Errorf("local URL %s: local=%v err=%v", localURL, local, err)
		}
	}

	remote := "https://inference.example.com/v1/chat/completions"
	if _, _, err := ValidateEndpoint(remote, nil, "m1", "s1", []DataClass{DataClassPixels}, now); !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected remote without grant to be denied, got %v", err)
	}

	grant := &EgressGrant{
		Endpoint:       "https://inference.example.com",
		Model:          "m1",
		SessionID:      "s1",
		AllowedClasses: map[DataClass]bool{DataClassAXText: true},
		ExpiresAt:      now.Add(5 * time.Minute),
	}
	if _, local, err := ValidateEndpoint(remote, grant, "m1", "s1", []DataClass{DataClassAXText}, now); err != nil || local {
		t.Fatalf("expected valid grant to allow ax_text, local=%v err=%v", local, err)
	}
	if _, _, err := ValidateEndpoint(remote, grant, "m1", "s1", []DataClass{DataClassPixels}, now); !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected pixels to be denied by ax_text-only grant, got %v", err)
	}
	if _, _, err := ValidateEndpoint(remote, grant, "m2", "s1", []DataClass{DataClassAXText}, now); !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected model mismatch to be denied, got %v", err)
	}
	if _, _, err := ValidateEndpoint(remote, grant, "m1", "s2", []DataClass{DataClassAXText}, now); !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected session mismatch to be denied, got %v", err)
	}
	if _, _, err := ValidateEndpoint(remote, grant, "m1", "s1", []DataClass{DataClassAXText}, now.Add(6*time.Minute)); !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected expired grant to be denied, got %v", err)
	}
}

func TestRestrictedHTTPClientBlocksRedirectAndRebind(t *testing.T) {
	t.Parallel()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redir.Close()

	client, err := NewRestrictedHTTPClient(redir.URL, EgressPolicy{}, nil, "m", "s", []DataClass{DataClassAXText})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Get(redir.URL)
	if !errors.Is(err, ErrRedirectDenied) {
		t.Fatalf("expected redirect denied, got %v", err)
	}

	rebindClient, err := NewRestrictedHTTPClient("http://localhost:9999", EgressPolicy{
		LookupIP: func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		},
	}, nil, "m", "s", []DataClass{DataClassAXText})
	if err != nil {
		t.Fatal(err)
	}
	_, err = rebindClient.Get("http://localhost:9999/v1/chat/completions")
	if !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected DNS rebind to public IP to be denied, got %v", err)
	}
}

func TestVisionChallengeAndProbe(t *testing.T) {
	t.Parallel()
	ch, err := NewVisionChallenge()
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Marker) != 6 {
		t.Fatalf("marker len = %d", len(ch.Marker))
	}
	img, err := png.Decode(bytes.NewReader(ch.PNG))
	if err != nil {
		t.Fatalf("challenge PNG invalid: %v", err)
	}
	if img.Bounds().Dx() < 80 || img.Bounds().Dy() < 40 {
		t.Fatalf("unexpected PNG bounds: %v", img.Bounds())
	}

	var gotPrompt string
	passSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotPrompt = string(b)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"`+ch.Marker+`"}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
	}))
	defer passSrv.Close()

	res, err := ProbeVisionSupport(t.Context(), OpenAICompat{BaseURL: passSrv.URL, DefaultModel: "vlm"}, "", ch)
	if err != nil || !res.Supported || !res.Matched {
		t.Fatalf("expected vision probe pass, got res=%#v err=%v", res, err)
	}
	if strings.Contains(strings.ToUpper(gotPrompt), strings.ToUpper(ch.Marker)) {
		t.Fatal("marker leaked into outbound request payload")
	}

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"WRONG1"}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
	}))
	defer failSrv.Close()
	res, err = ProbeVisionSupport(t.Context(), OpenAICompat{BaseURL: failSrv.URL, DefaultModel: "vlm"}, "", ch)
	if err != nil || res.Supported || res.Matched || res.Reason != "marker_mismatch" {
		t.Fatalf("expected marker mismatch, got res=%#v err=%v", res, err)
	}
}

func TestCompleteStructuredRefusesUnrestrictedClient(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unrestricted HTTP client must never reach server")
	}))
	defer srv.Close()

	_, err := OpenAICompat{BaseURL: srv.URL, DefaultModel: "vlm", HTTP: &http.Client{}}.CompleteStructured(t.Context(), StructuredRequest{
		Messages: []MultimodalMessage{{Role: "user", Text: "hi"}},
	})
	if !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected ErrEgressDenied for unrestricted client, got %v", err)
	}
}

func TestRestrictedClientRevalidatesGrantAndOriginPerRequest(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	activeGrant := &EgressGrant{
		Endpoint:       "https://inference.example.com",
		Model:          "m1",
		SessionID:      "s1",
		AllowedClasses: map[DataClass]bool{DataClassAXText: true},
		ExpiresAt:      now.Add(1 * time.Minute),
	}
	cli, err := NewRestrictedHTTPClientWithProvider("https://inference.example.com/v1/chat/completions", EgressPolicy{
		Now: func() time.Time { return now },
	}, func() *EgressGrant { return activeGrant }, "m1", "s1", []DataClass{DataClassAXText})
	if err != nil {
		t.Fatal(err)
	}
	if !IsRestrictedHTTPClient(cli) {
		t.Fatal("expected IsRestrictedHTTPClient=true")
	}

	// Cross-origin request on reused client MUST fail.
	otherReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://evil.example.com/v1/chat/completions", nil)
	if _, err := cli.Do(otherReq); !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected cross-origin request denied on reused client, got %v", err)
	}

	// Expiring grant mid-session MUST fail on the very next request without recreating client.
	now = now.Add(2 * time.Minute)
	expiredReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://inference.example.com/v1/chat/completions", nil)
	if _, err := cli.Do(expiredReq); !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected expired grant denied on reused client, got %v", err)
	}

	// Revoking grant (nil) also fails immediately.
	activeGrant = nil
	now = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	if _, err := cli.Do(expiredReq); !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected revoked grant denied on reused client, got %v", err)
	}
}

func TestCompleteStructuredRedactsProviderErrors(t *testing.T) {
	t.Parallel()
	const canary = "CANARY_PROVIDER_SECRET_BODY_12345"
	for _, code := range []int{http.StatusBadRequest, http.StatusServiceUnavailable} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, canary, code)
		}))
		_, err := OpenAICompat{BaseURL: srv.URL, DefaultModel: "vlm"}.CompleteStructured(t.Context(), StructuredRequest{
			Messages: []MultimodalMessage{{Role: "user", Text: "hi"}},
		})
		srv.Close()
		if err == nil {
			t.Fatalf("code %d: expected error", code)
		}
		if strings.Contains(err.Error(), canary) {
			t.Fatalf("code %d: provider error body leaked canary: %v", code, err)
		}
		var se *StatusError
		if !errors.As(err, &se) || se.Body != "[redacted]" {
			t.Fatalf("code %d: expected redacted StatusError, got %v", code, err)
		}
	}

	// Malformed JSON response must also not leak body contents.
	badJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, canary)
	}))
	defer badJSON.Close()
	_, err := OpenAICompat{BaseURL: badJSON.URL, DefaultModel: "vlm"}.CompleteStructured(t.Context(), StructuredRequest{
		Messages: []MultimodalMessage{{Role: "user", Text: "hi"}},
	})
	if err == nil || strings.Contains(err.Error(), canary) {
		t.Fatalf("malformed response leaked canary: %v", err)
	}
}

func TestCompleteStructuredRejectsPixelsWithoutPixelGrant(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	axOnlyGrant := &EgressGrant{
		Endpoint:       "https://inference.example.com",
		Model:          "vlm",
		SessionID:      "s1",
		AllowedClasses: map[DataClass]bool{DataClassAXText: true},
		ExpiresAt:      now.Add(5 * time.Minute),
	}
	// Passing image parts MUST automatically require DataClassPixels even if caller omits it.
	_, err := OpenAICompat{BaseURL: "https://inference.example.com/v1", DefaultModel: "vlm"}.CompleteStructured(t.Context(), StructuredRequest{
		Messages: []MultimodalMessage{
			{Role: "user", Parts: []ContentPart{TextPart("look"), PNGImagePart([]byte{1, 2, 3}, "low")}},
		},
		Egress: &EgressContext{
			Policy:    EgressPolicy{Now: func() time.Time { return now }},
			Grant:     axOnlyGrant,
			SessionID: "s1",
		},
	})
	if !errors.Is(err, ErrEgressDenied) {
		t.Fatalf("expected image part to require DataClassPixels grant, got %v", err)
	}
}

func TestReusedStructuredTransportCannotExpandScope(t *testing.T) {
	now := time.Now()
	g := &EgressGrant{Model: "model", SessionID: "session", Endpoint: "https://fixture.invalid", AllowedClasses: map[DataClass]bool{DataClassAXText: true, DataClassPixels: true}, ExpiresAt: now.Add(time.Minute)}
	var checks int
	var dialed bool
	client, err := NewRestrictedHTTPClientWithProvider(g.Endpoint, EgressPolicy{Now: func() time.Time { return now }, LookupIP: func(context.Context, string) ([]net.IP, error) {
		dialed = true
		return nil, errors.New("unexpected lookup")
	}}, func() *EgressGrant {
		checks++
		if checks >= 3 {
			g.AllowedClasses[DataClassPixels] = false
		}
		return g
	}, "model", "session", []DataClass{DataClassAXText})
	if err != nil {
		t.Fatal(err)
	}
	c := OpenAICompat{BaseURL: g.Endpoint, HTTP: client, DefaultModel: "model"}
	req := StructuredRequest{Messages: []MultimodalMessage{{Role: "user", Parts: []ContentPart{PNGImagePart([]byte{1}, "high")}}}, Egress: &EgressContext{SessionID: "session"}}
	if _, err := c.CompleteStructured(t.Context(), req); !errors.Is(err, ErrEgressDenied) || dialed || checks < 3 {
		t.Fatalf("expected class revocation at transport, got %v (%d checks)", err, checks)
	}
	req.Egress.SessionID = "another"
	if _, err := c.CompleteStructured(t.Context(), req); !errors.Is(err, ErrEgressDenied) || dialed {
		t.Fatal("session change admitted")
	}
	g.ExpiresAt = time.Time{}
	if _, _, err := ValidateEndpoint(g.Endpoint, g, g.Model, g.SessionID, nil, now); !errors.Is(err, ErrEgressDenied) {
		t.Fatal("missing expiry accepted")
	}
}

func TestMalformedEndpointIsRedacted(t *testing.T) {
	const marker = "CANARY_BAD_URL"
	_, err := OpenAICompat{BaseURL: "http://%/" + marker, DefaultModel: "m"}.CompleteStructured(t.Context(), StructuredRequest{})
	if err == nil || strings.Contains(err.Error(), marker) {
		t.Fatal("malformed endpoint was not redacted")
	}
}

// An explicit, synthetic-only lab check. No desktop pixels or stored credentials.
func TestLocalVisionChallenge(t *testing.T) {
	if os.Getenv("MANIFOLD_TEST_CUA_VISION") != "1" {
		t.Skip("opt-in local model challenge")
	}
	base, model := os.Getenv("MANIFOLD_TEST_CUA_ENDPOINT"), os.Getenv("MANIFOLD_TEST_CUA_MODEL")
	if base == "" || model == "" {
		t.Fatal("set candidate loopback base URL and model")
	}
	challenge, err := NewVisionChallenge()
	if err != nil {
		t.Fatal(err)
	}
	result, err := ProbeVisionSupport(t.Context(), OpenAICompat{BaseURL: base}, model, challenge)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Matched || !result.Supported {
		t.Fatal("synthetic image challenge failed")
	}
}

func TestRejectMalformedStructuredContent(t *testing.T) {
	const marker = "CANARY_MALFORMED_MODEL_OUTPUT"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": marker}}}})
	}))
	defer srv.Close()
	_, err := OpenAICompat{BaseURL: srv.URL, DefaultModel: "fixture"}.CompleteStructured(t.Context(), StructuredRequest{ResponseFormat: &ResponseFormat{Type: "json_object"}})
	if err == nil || strings.Contains(err.Error(), marker) {
		t.Fatal("malformed model output escaped validation")
	}
}
