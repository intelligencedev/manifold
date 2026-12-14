package openai

import (
	"manifold/internal/config"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVideoDoesNotFollowProviderSuppliedForeignURLs(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected cross-origin request") }))
	defer s.Close()
	client := New(config.OpenAIConfig{BaseURL: "http://127.0.0.1:1/v1", APIKey: "fixture"}, s.Client())
	if _, err := client.downloadGeneratedVideo(t.Context(), s.URL+"/result", ""); err == nil {
		t.Error("download allowed")
	}
	if _, err := client.doVideoJSON(t.Context(), http.MethodGet, s.URL+"/status", nil); err == nil {
		t.Error("poll allowed")
	}
}
