package judgment

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEvaluateMedia(t *testing.T) {
	t.Parallel()
	for _, protocol := range []string{"systemone", "openai"} {
		for name, tc := range map[string]struct {
			media Media
			want  string
		}{
			"none":    {want: `{}`},
			"picture": {media: Media{Images: [][]byte{{1}}}, want: `{"images":["data:image/png;base64,AQ=="]}`},
			"jpeg":    {media: Media{Images: [][]byte{{0xff, 0xd8, 0xff, 0xe0}}}, want: `{"images":["data:image/jpeg;base64,/9j/4A=="]}`},
			"recording": {media: Media{Frames: [][]byte{{1}, {2}}}, want: `{"videos":[{
				"frames":["data:image/png;base64,AQ==","data:image/png;base64,Ag=="],
				"timestamps":[0,0.5],"duration":1}]}`},
		} {
			t.Run(protocol+" "+name, func(t *testing.T) {
				t.Parallel()
				var sent map[string]json.RawMessage
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					_ = json.Unmarshal(body, &sent)
					if protocol == "openai" {
						_, _ = io.WriteString(w, `{"model":"m","answers":[{"name":"q","type":"predicate","probability":0.25}]}`)
						return
					}
					_, _ = io.WriteString(w, `{"model":"m","answers":{"q":{"type":"noul","noul":0.25}}}`)
				}))
				defer srv.Close()
				c, err := NewDecisions(srv.URL, protocol, "m", "", time.Second, 0)
				require.NoError(t, err)
				res, err := c.EvaluateMedia(t.Context(), "state", tc.media, map[string]Question{"q": Noul("?")})
				require.NoError(t, err)
				require.InDelta(t, 0.25, res.Answers["q"].Noul, 0)
				got := map[string]json.RawMessage{}
				for _, k := range []string{"images", "videos"} {
					if v, ok := sent[k]; ok {
						got[k] = v
					}
				}
				raw, err := json.Marshal(got)
				require.NoError(t, err)
				require.JSONEq(t, tc.want, string(raw))
				require.Contains(t, sent, "questions")
			})
		}
	}
	c, err := NewDecisions("http://127.0.0.1:1", "systemone", "m", "", time.Second, 0)
	require.NoError(t, err)
	_, err = c.EvaluateMedia(t.Context(), "state", Media{Images: [][]byte{{1}}, Frames: [][]byte{{1}}}, map[string]Question{"q": Noul("?")})
	require.ErrorContains(t, err, "not both")
	_, err = (&Client{evaluator: sdkEvaluator{}}).EvaluateMedia(t.Context(), "state", Media{Images: [][]byte{{1}}}, nil)
	require.ErrorContains(t, err, "takes no pictures")
}

func TestSupportsMedia(t *testing.T) {
	t.Parallel()
	for endpoint, want := range map[string]bool{
		"http://192.168.1.2:9/v1/systemone":    true,
		"https://api.openai.com/v1/decisions":  false,
		"https://API.OpenAI.com:443/decisions": false,
		"":                                     false,
	} {
		require.Equal(t, want, SupportsMedia(endpoint), endpoint)
	}
}
