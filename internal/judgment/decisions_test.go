package judgment

import (
	"encoding/json"
	"fmt"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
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
					fmt.Fprint(w, `{"model":"selected","answers":[{"name":"check","type":"predicate","probability":0.75}]}`)
				} else {
					require.Equal(t, "test", body["state"])
					fmt.Fprint(w, `{"model":"selected","answers":{"check":{"type":"noul","noul":0.75}}}`)
				}
			}))
			defer server.Close()
			c, err := NewDecisions(server.URL, protocol, "selected", time.Second, 0)
			require.NoError(t, err)
			res, err := c.Evaluate(t.Context(), "test", map[string]Question{"check": Noul("Is it true?")})
			require.NoError(t, err)
			require.Equal(t, 0.75, res.Answers["check"].Noul)
		})
	}
}
