package chromium

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/browser"
	"manifold/internal/persistence/sqlite"
)

// Two accounts on the same origin, two independent contexts, two generations.
// The site owns the account sentinel. Never check a driver-supplied account ID.
func TestConcurrentManagedRuns(t *testing.T) {
	path := os.Getenv("MANIFOLD_TEST_HEADLESS_SHELL")
	if path == "" {
		t.Skip("explicit headless shell required")
	}
	d, e := New(path)
	require.NoError(t, e)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><style>body{background:#050505;color:white}</style><h1>loaded</h1><p></p><script>
 localStorage.account=localStorage.account||location.pathname;
 document.querySelector('p').textContent='account '+localStorage.account;
 setInterval(()=>document.title=Date.now(),30)
 </script>`)
	}))
	defer site.Close()
	d.fixture = site.URL
	db, e := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "managed.sqlite"), WAL: true, MaxOpenConns: 1})
	require.NoError(t, e)
	defer db.Close()
	s, e := browser.New(t.Context(), db, d, make([]byte, 32))
	require.NoError(t, e)
	for gen := range 2 {
		t.Run(fmt.Sprint(gen), func(t *testing.T) {
			for i := range 2 {
				t.Run(fmt.Sprint(i), func(t *testing.T) {
					t.Parallel()
					account := fmt.Sprintf("/%d-%d", gen, i)
					scope := browser.Scope{User: int64(i + 1), Chat: fmt.Sprint(i), Project: "temporary", Run: account, Agent: "orchestrator"}
					b, e := s.Bind(t.Context(), scope, site.URL, false)
					require.NoError(t, e)
					defer func() { require.NoError(t, s.Revoke(context.Background(), scope.User, scope.Chat)) }()
					var doc string
					for n := range 25 {
						c := browser.Command{Action: "observe", Document: doc}
						switch n % 5 {
						case 0:
							c = browser.Command{Action: "open", URL: site.URL + "/again"}
							if n == 0 {
								c.URL = site.URL + account
							}
						case 1:
							c.Action = "wait"
							c.Values = []string{"account " + account}
						case 2:
							c.Action = "capture"
						}
						o, err := s.Run(t.Context(), b, fmt.Sprint(n), c)
						require.NoError(t, err)
						require.Contains(t, o.Text, "account "+account)
						doc = o.Document
						if c.Action == "capture" {
							data, e := s.Evidence(t.Context(), b, o.Evidence)
							require.NoError(t, e)
							img, e := png.Decode(bytes.NewReader(data))
							require.NoError(t, e)
							r, g, bl, a := img.At(500, 500).RGBA()
							require.EqualValues(t, 65535, a)
							require.EqualValues(t, 5*257, r)
							require.Equal(t, r, g)
							require.Equal(t, r, bl)
						}
					}
					ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
					defer cancel()
					_, err := s.Run(ctx, b, "timeout", browser.Command{Action: "wait", Values: []string{"never appears"}})
					require.Error(t, err)
					require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
				})
			}
		})
	}
	require.Empty(t, d.tabs)
	var n int
	require.NoError(t, db.QueryRow("select count(*) from browser_evidence").Scan(&n))
	require.Zero(t, n)
}
