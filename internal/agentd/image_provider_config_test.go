package agentd

import (
	"testing"

	"manifold/internal/config"
)

func TestImageProviderCredentialScope(t *testing.T) {
	chat := config.OpenAIConfig{BaseURL: "https://chat.example/v1", APIKey: "chat", ExtraHeaders: map[string]string{"Authorization": "chat"}, CodexAccount: true}
	image := config.ImageToolConfig{BaseURL: "http://vision.example/v1", APIKeySecret: "vision"}
	for _, tc := range []struct{ url, key, want string }{
		{image.BaseURL + "/", "vision", "vision"},
		{image.BaseURL, "", ""},
		{"https://other.example/v1", "vision", ""},
		{chat.BaseURL, "vision", ""},
	} {
		got := imageProviderConfig(chat, image, tc.url, tc.key)
		if got.APIKey != tc.want || got.ExtraHeaders != nil || got.CodexAccount {
			t.Errorf("incorrect credential scope for %s", tc.url)
		}
	}
	image.APIKeySecret = ""
	if imageProviderConfig(chat, image, chat.BaseURL, "").APIKey != "chat" {
		t.Error("same-provider key missing")
	}
}
