package providerauth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"manifold/internal/credentials"
)

const (
	anthropicAccountProvider = "anthropic-account"
	anthropicClientID        = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	anthropicOAuthBeta       = "oauth-2025-04-20"
)

func init() {
	registerDescriptor(Descriptor{
		Provider:        anthropicAccountProvider,
		ClientID:        anthropicClientID,
		AuthorizeURL:    "https://claude.ai/oauth/authorize",
		TokenURL:        "https://api.anthropic.com/v1/oauth/token",
		Scope:           "org:create_api_key user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload",
		CallbackPorts:   []int{54545},
		CallbackPath:    "/callback",
		AuthorizeParams: func() map[string]string { return map[string]string{"code": "true"} },
		Exchange:        exchangeAnthropicAccount,
		Refresh:         refreshAnthropicAccount,
		Decorate:        decorateAnthropicAccount,
	})
}

func decorateAnthropicAccount(req *http.Request, cred credentials.Credential) {
	req.Header.Set("Authorization", "Bearer "+cred.AccessToken)
	req.Header.Del("x-api-key")
	existing := req.Header.Get("anthropic-beta")
	if !containsHeaderValue(existing, anthropicOAuthBeta) {
		if existing == "" {
			req.Header.Set("anthropic-beta", anthropicOAuthBeta)
		} else {
			req.Header.Set("anthropic-beta", existing+","+anthropicOAuthBeta)
		}
	}
}

func containsHeaderValue(values, needle string) bool {
	for _, value := range strings.Split(values, ",") {
		if strings.TrimSpace(value) == needle {
			return true
		}
	}
	return false
}

type anthropicTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Account      struct {
		UUID         string `json:"uuid"`
		EmailAddress string `json:"email_address"`
	} `json:"account"`
	Organization struct {
		UUID string `json:"uuid"`
		Name string `json:"name"`
	} `json:"organization"`
}

func exchangeAnthropicAccount(ctx context.Context, client *http.Client, code, verifier, redirectURI, state string) (credentials.Credential, error) {
	if index := strings.Index(code, "#"); index >= 0 {
		if fragment := code[index+1:]; fragment != "" {
			state = fragment
		}
		code = code[:index]
	}
	response, err := postAnthropicToken(ctx, client, map[string]string{"grant_type": "authorization_code", "client_id": anthropicClientID, "code": code, "state": state, "redirect_uri": redirectURI, "code_verifier": verifier}, false)
	if err != nil {
		return credentials.Credential{}, err
	}
	return anthropicCredential(response), nil
}

func refreshAnthropicAccount(ctx context.Context, client *http.Client, previous credentials.Credential) (credentials.Credential, error) {
	response, err := postAnthropicToken(ctx, client, map[string]string{"grant_type": "refresh_token", "client_id": anthropicClientID, "refresh_token": previous.RefreshToken}, true)
	if err != nil {
		return credentials.Credential{}, err
	}
	credential := anthropicCredential(response)
	if credential.RefreshToken == "" {
		credential.RefreshToken = previous.RefreshToken
	}
	return credential, nil
}

func postAnthropicToken(ctx context.Context, client *http.Client, body map[string]string, refresh bool) (anthropicTokenResponse, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return anthropicTokenResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.anthropic.com/v1/oauth/token", bytes.NewReader(payload))
	if err != nil {
		return anthropicTokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if refresh {
		req.Header.Set("anthropic-beta", anthropicOAuthBeta)
		req.Header.Set("User-Agent", "anthropic-sdk-typescript/0.94.0 userOAuthProvider")
	}
	resp, err := providerClient(client).Do(req)
	if err != nil {
		return anthropicTokenResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return anthropicTokenResponse{}, fmt.Errorf("Anthropic OAuth token endpoint returned HTTP %d", resp.StatusCode)
	}
	var token anthropicTokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&token); err != nil {
		return anthropicTokenResponse{}, fmt.Errorf("decode Anthropic OAuth token response: %w", err)
	}
	if strings.TrimSpace(token.AccessToken) == "" {
		return anthropicTokenResponse{}, fmt.Errorf("Anthropic OAuth token response did not include an access token")
	}
	return token, nil
}

func anthropicCredential(token anthropicTokenResponse) credentials.Credential {
	now := time.Now()
	expiresAt := now.Add(time.Duration(token.ExpiresIn) * time.Second).Add(-5 * time.Minute)
	if expiresAt.Before(now) {
		expiresAt = now
	}
	return credentials.Credential{Kind: credentials.KindOAuth, AccessToken: token.AccessToken, RefreshToken: token.RefreshToken, ExpiresAt: expiresAt, AccountID: token.Account.UUID, Email: token.Account.EmailAddress, OrgID: token.Organization.UUID, OrgName: token.Organization.Name}
}
