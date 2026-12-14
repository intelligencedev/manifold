package mcpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOAuthStateBinding(t *testing.T) {
	t.Parallel()
	const state = "fixture"
	const target = "https://fixture.invalid/mcp"
	const prefix = state + "|" + target + "|"
	for _, tc := range []struct{ name, value, verifier, resource string }{
		{"missing", "", "", ""},
		{"no verifier", prefix + "0|12", "", ""},
		{"different state", "other|" + target + "|0|12", "fixture", ""},
		{"invalid owner", prefix + "invalid|12", "fixture", ""},
		{"negative owner", prefix + "-1|12", "fixture", ""},
		{"invalid server", prefix + "0|invalid", "fixture", ""},
		{"negative server", prefix + "0|-3", "fixture", ""},
		{"overflow", prefix + "0|9223372036854775808", "fixture", ""},
		{"default resource", prefix + "0|12", "fixture", target},
		{"explicit resource", prefix + "0|12|https://fixture.invalid/", "fixture", "https://fixture.invalid/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/callback?state="+state, nil)
			if tc.value != "" {
				req.AddCookie(&http.Cookie{Name: OAuthCookieName("state-", state), Value: tc.value})
			}
			if tc.verifier != "" {
				req.AddCookie(&http.Cookie{Name: OAuthCookieName("pkce-", state), Value: tc.verifier})
			}
			rec := httptest.NewRecorder()
			got, ok := ReadOAuthCallbackState(rec, req, "state-", "pkce-")
			if tc.resource == "" {
				require.False(t, ok)
				require.Zero(t, got)
				require.Equal(t, 400, rec.Code)
				require.NotContains(t, rec.Body.String(), target)
				return
			}
			require.True(t, ok)
			require.Zero(t, got.UserID)
			require.EqualValues(t, 12, got.ServerID)
			require.Equal(t, tc.resource, got.Resource)
			require.Equal(t, tc.verifier, got.PKCEVerifier)
		})
	}
}

func TestOAuthRedirectDispatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name               string
		bootstrap          bool
		method, path, body string
		code               int
		owner              int64
	}{
		{"user", false, "POST", "/", `{"serverId":7}`, 200, 18},
		{"setup", true, "GET", "/?serverId=7", "", 302, 0},
		{"unknown owner", false, "POST", "/", `{"serverId":7}`, 401, 0},
		{"forbidden", true, "GET", "/?serverId=7", "", 403, 0},
		{"invalid input", false, "POST", "/", "{", 400, 0},
		{"no server", true, "GET", "/", "", 400, 0},
		{"wrong method", true, "POST", "/", "", 405, 0},
		{"provider refused", false, "POST", "/", `{"serverId":7}`, 502, 18},
		{"setup refused", true, "GET", "/?serverId=7", "", 502, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const fixture = "https://fixture.invalid/authorize"
			calls := 0
			deps := OAuthHandlerDeps{
				AuthEnabled: func() bool { return tc.name == "forbidden" },
				RequireUserID: func(*http.Request) (int64, error) {
					if tc.code == 401 {
						return 0, errors.New("signed out")
					}
					return 18, nil
				},
				PrepareRedirect: func(_ http.ResponseWriter, _ *http.Request, owner int64, in OAuthStartRequest) (string, int, error) {
					calls++
					require.Equal(t, tc.owner, owner)
					require.EqualValues(t, 7, in.ServerID)
					if tc.code == 502 {
						return "", 502, errors.New("private provider details")
					}
					return fixture, 200, nil
				},
			}
			handler := OAuthStartHandler(deps)
			if tc.bootstrap {
				handler = OAuthBootstrapHandler(deps)
			}
			rec := httptest.NewRecorder()
			handler(rec, httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader(tc.body)))
			require.Equal(t, tc.code, rec.Code)
			require.NotContains(t, rec.Body.String(), "private")
			switch tc.code {
			case 200:
				require.JSONEq(t, `{"redirectUrl":"https://fixture.invalid/authorize"}`, rec.Body.String())
			case 302:
				require.Equal(t, fixture, rec.Header().Get("Location"))
			case 502:
				require.Empty(t, rec.Header().Get("Location"))
			default:
				require.Zero(t, calls)
				return
			}
			require.Equal(t, 1, calls)
		})
	}
}
