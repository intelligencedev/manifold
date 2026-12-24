package judgment

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDecisionsConfiguredEndpoint(t *testing.T) {
	for _, protocol := range []string{"systemone", "openai"} {
		t.Run(protocol, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				require.Equal(t, "selected", body["model"])
				require.Empty(t, r.Header.Get("Authorization"))
				if protocol == "openai" {
					require.Equal(t, "test", body["input"])
					qs := body["questions"].([]any)
					require.Equal(t, []any{map[string]any{"value": "yes", "description": "allow"}}, qs[1].(map[string]any)["choices"])
					require.Equal(t, []any{map[string]any{"label": "low", "description": "low"}, map[string]any{"label": "high", "description": "high"}}, qs[2].(map[string]any)["levels"])
					fmt.Fprint(w, `{"model":"selected","answers":[{"name":"choice","type":"choice","choice":"yes"},{"name":"score","type":"score","score":1},{"name":"check","type":"predicate","probability":0.75}]}`)
				} else {
					require.Equal(t, "test", body["state"])
					fmt.Fprint(w, `{"model":"selected","answers":{"choice":{"type":"choice","choice":"yes","confidence":1,"probabilities":{"yes":1}},"score":{"type":"score","score":1,"confidence":1,"legend":{"0":"low","1":"high"},"probabilities":{"0":0,"1":1}},"check":{"type":"noul","noul":0.75}}}`)
				}
			}))
			defer server.Close()
			c, err := NewDecisions(server.URL, protocol, "selected", "", time.Second, 0)
			require.NoError(t, err)
			res, err := c.Evaluate(t.Context(), "test", map[string]Question{"check": Noul("Is it true?"), "choice": Choice("Allow?", map[string]string{"yes": "allow"}), "score": Score("Rank", []string{"low", "high"})})
			require.NoError(t, err)
			require.Equal(t, "yes", res.Answers["choice"].Choice)
			require.Equal(t, 1.0, res.Answers["score"].Score)
			require.Equal(t, 0.75, res.Answers["check"].Noul)
		})
	}
}

func TestServiceIsolatesDestinationFailures(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; http.Error(w, "offline", 503) }))
	defer server.Close()
	d := Destination{Endpoint: server.URL, Model: "test", Protocol: "systemone", Timeout: time.Second}
	var s Service
	for i := 0; i < 4; i++ {
		_, err := s.Evaluate(t.Context(), d, "test", map[string]Question{"test": Noul("relevant?")})
		require.Error(t, err)
	}
	require.Equal(t, 3, calls)
	d.Model = "new-model"
	_, err := s.Evaluate(t.Context(), d, "test", map[string]Question{"test": Noul("relevant?")})
	require.Error(t, err)
	require.Equal(t, 4, calls)
}

func TestOpenAIRequestWithKeyedAnswers(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["input"] != "state" {
			http.Error(w, "wrong request", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"model":"m","answers":{"check":{"type":"noul","noul":0.75},"pick":{"type":"choice","choice":"yes","confidence":0.5,"probabilities":{"yes":0.75,"no":0.25}}}}`)
	}))
	defer server.Close()
	c, err := NewDecisions(server.URL, "openai", "m", "", time.Second, 0)
	require.NoError(t, err)
	res, err := c.Evaluate(t.Context(), "state", map[string]Question{"check": Noul("?"), "pick": Choice("?", map[string]string{"yes": "y", "no": "n"})})
	require.NoError(t, err)
	require.InDelta(t, 0.75, res.Answers["check"].Noul, 0)
	require.Equal(t, "yes", res.Answers["pick"].Choice)
	require.InDelta(t, 0.5, res.Answers["pick"].Confidence, 0)
	_, err = c.Evaluate(t.Context(), "state", map[string]Question{"other": Noul("?")})
	require.Error(t, err, "answers must match the questions")
}
