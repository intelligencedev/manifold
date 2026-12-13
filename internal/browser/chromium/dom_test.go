package chromium

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/browser"
	"manifold/internal/persistence/sqlite"
)

func TestDraft(t *testing.T) {
	path := os.Getenv("MANIFOLD_TEST_HEADLESS_SHELL")
	if path == "" {
		t.Skip("headless-shell required")
	}
	d, err := New(path)
	require.NoError(t, err)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<input type=text aria-label="City"><input type=password value="hidden-secret"><p>untouched</p><script>
 const input=document.querySelector('input')
 input.onchange=()=>document.querySelector('p').textContent='city '+input.value
 document.querySelectorAll=()=>{throw Error("page context should never be used")}
 </script>`)
	}))
	defer site.Close()
	d.fixture = site.URL
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	db, e := sqlite.Open(ctx, sqlite.Config{Path: filepath.Join(t.TempDir(), "draft.sqlite"), WAL: true})
	require.NoError(t, e)
	defer db.Close()
	svc, e := browser.New(ctx, db, d, make([]byte, 32))
	require.NoError(t, e)
	b, e := svc.Bind(ctx, browser.Scope{User: 1, Chat: "chat", Project: "p", Agent: "orchestrator", Run: "one"}, site.URL, true)
	require.NoError(t, e)
	defer d.Release(b.ID)
	o, e := svc.Run(ctx, b, "open", browser.Command{Action: "open", URL: site.URL})
	require.NoError(t, e)
	require.NotContains(t, o.Text, "hidden-secret")
	_, e = svc.Run(ctx, b, "capture", browser.Command{Action: "capture"})
	require.ErrorIs(t, e, browser.Denied)
	match := regexp.MustCompile(`\[([0-9a-f-]+)\] fill City`).FindStringSubmatch(o.Text)
	require.Len(t, match, 2, o.Text)
	cmd := browser.Command{Action: "fill", Ref: match[1], Document: o.Document, Values: []string{"Paris"}}
	label, e := d.Describe(b, cmd)
	require.NoError(t, e)
	require.Equal(t, "City", label)
	_, e = svc.Run(ctx, b, "edit", cmd)
	require.ErrorIs(t, e, browser.Denied)
	require.NoError(t, svc.Approve(ctx, b, cmd, b.Digest(cmd)))
	o, e = svc.Run(ctx, b, "edit", cmd)
	require.NoError(t, e)
	require.True(t, o.Verified)
	o, e = svc.Run(ctx, b, "check", browser.Command{Action: "observe"})
	require.NoError(t, e)
	require.Contains(t, o.Text, "city Paris")
	_, e = d.Describe(b, cmd)
	require.ErrorIs(t, e, browser.Stale)
}
