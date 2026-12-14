package providerauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"manifold/internal/credentials"
)

const (
	openAIAccountProvider = "openai-account"
	openAIClientID        = "app_EMoamEEZ73f0CkXaXp7hrann"
	openAIOriginator      = "codex_cli_rs"
)

func init() {
	registerDescriptor(Descriptor{
		Provider:      openAIAccountProvider,
		ClientID:      openAIClientID,
		AuthorizeURL:  "https://auth.openai.com/oauth/authorize",
		TokenURL:      "https://auth.openai.com/oauth/token",
		Scope:         "openid profile email offline_access api.connectors.read api.connectors.invoke",
		CallbackPorts: []int{1455, 1457},
		CallbackPath:  "/auth/callback",
		AuthorizeParams: func() map[string]string {
			return map[string]string{
				"id_token_add_organizations": "true",
				"codex_cli_simplified_flow":  "true",
				"originator":                 openAIOriginator,
			}
		},
		Exchange: exchangeOpenAIAccount,
		Refresh:  refreshOpenAIAccount,
		Decorate: decorateOpenAIAccount,
	})
}

func decorateOpenAIAccount(req *http.Request, cred credentials.Credential) {
	req.Header.Set("Authorization", "Bearer "+cred.AccessToken)
	req.Header.Del("x-api-key")
	req.Header.Set("originator", openAIOriginator)
	if cred.AccountID != "" {
		req.Header.Set("chatgpt-account-id", cred.AccountID)
	}
}

type openAITokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

func exchangeOpenAIAccount(ctx context.Context, client *http.Client, code, verifier, redirectURI, _ string) (credentials.Credential, error) {
	values := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {openAIClientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	response, err := postForm(ctx, client, "https://auth.openai.com/oauth/token", values)
	if err != nil {
		return credentials.Credential{}, err
	}
	accountID, email, err := openAIIdentity(response.IDToken)
	if err != nil {
		return credentials.Credential{}, err
	}
	if accountID == "" {
		return credentials.Credential{}, fmt.Errorf("openai OAuth response did not include a ChatGPT account id")
	}
	return openAICredential(response, accountID, email), nil
}

func refreshOpenAIAccount(ctx context.Context, client *http.Client, previous credentials.Credential) (credentials.Credential, error) {
	values := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {openAIClientID},
		"refresh_token": {previous.RefreshToken},
	}
	response, err := postForm(ctx, client, "https://auth.openai.com/oauth/token", values)
	if err != nil {
		return credentials.Credential{}, err
	}
	credential := openAICredential(response, previous.AccountID, previous.Email)
	if credential.RefreshToken == "" {
		credential.RefreshToken = previous.RefreshToken
	}
	if credential.IDToken == "" {
		credential.IDToken = previous.IDToken
	}
	return credential, nil
}

func openAICredential(response openAITokenResponse, accountID, email string) credentials.Credential {
	now := time.Now()
	expiresAt := now.Add(time.Duration(response.ExpiresIn) * time.Second).Add(-5 * time.Minute)
	if expiresAt.Before(now) {
		expiresAt = now
	}
	return credentials.Credential{Kind: credentials.KindOAuth, AccessToken: response.AccessToken, RefreshToken: response.RefreshToken, IDToken: response.IDToken, ExpiresAt: expiresAt, Scope: response.Scope, AccountID: accountID, Email: email}
}

func postForm(ctx context.Context, client *http.Client, endpoint string, values url.Values) (openAITokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return openAITokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := providerClient(client).Do(req)
	if err != nil {
		return openAITokenResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return openAITokenResponse{}, fmt.Errorf("OAuth token endpoint returned HTTP %d", resp.StatusCode)
	}
	var token openAITokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&token); err != nil {
		return openAITokenResponse{}, fmt.Errorf("decode OAuth token response: %w", err)
	}
	if strings.TrimSpace(token.AccessToken) == "" {
		return openAITokenResponse{}, fmt.Errorf("OAuth token response did not include an access token")
	}
	return token, nil
}

func openAIIdentity(idToken string) (accountID, email string, err error) {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 || parts[1] == "" {
		return "", "", fmt.Errorf("invalid OpenAI ID token")
	}
	// The ID token came from the TLS-authenticated issuer. Decoding this payload
	// only extracts routing metadata; signature verification would add a JWKS
	// dependency without improving the credential exchange's trust boundary.
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", fmt.Errorf("decode OpenAI ID token payload: %w", err)
	}
	var claims struct {
		Email   string `json:"email"`
		Profile struct {
			Email string `json:"email"`
		} `json:"https://api.openai.com/profile"`
		Auth struct {
			AccountID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", "", fmt.Errorf("decode OpenAI ID token claims: %w", err)
	}
	if claims.Email == "" {
		claims.Email = claims.Profile.Email
	}
	return claims.Auth.AccountID, claims.Email, nil
}
