package chromium

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/browser"
)

func TestIsolation(t *testing.T) {
	_, e := New("/usr/bin/false")
	require.Error(t, e)
	for _, addr := range []string{"https://127.0.0.1", "http://example.org", "https://[::1]", "https://169.254.169.254", "https://192.168.1.7"} {
		_, _, e := boundary(t.Context(), addr, false)
		require.Error(t, e)
	}
}
func TestManagedFixture(t *testing.T) {
	path := os.Getenv("MANIFOLD_TEST_HEADLESS_SHELL")
	if path == "" {
		t.Skip("headless-shell only")
	}
	d, e := New(path)
	require.NoError(t, e)
	var denied, posted atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { denied.Add(1) }))
	defer other.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posted.Add(1)
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, other.URL, 302)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<h1>fixture</h1><div id="host"></div><img src="%s"><p>waiting</p><a href="/detail">Next</a><iframe srcdoc="<h2>Embedded</h2>"></iframe>
 <table><tr><td>A</td><td>-7</td><td>kg</td></tr></table><div style="height:900px"></div><h2>final row</h2>
 <script>fetch('/send',{method:'POST'}).catch(()=>{});confirm("blocked");
 document.querySelector("#host").attachShadow({mode:"open"}).innerHTML="<button>continue</button>";
 localStorage.id=localStorage.id||location.pathname;
 setTimeout(()=>document.querySelector('p').textContent='loaded '+localStorage.id,250)
 </script>`, other.URL)
	}))
	defer site.Close()
	d.fixture = site.URL
	for _, id := range []string{"alice", "bob"} {
		b := browser.Binding{ID: id, Origin: site.URL}
		defer d.Release(id)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		_, e = d.Execute(ctx, b, browser.Command{Action: "open", URL: site.URL + "/" + id}, "1")
		require.NoError(t, e)
		o, e := d.Execute(ctx, b, browser.Command{Action: "wait", Values: []string{"loaded /" + id}}, "2")
		require.NoError(t, e)
		require.Contains(t, o.Text, "continue")
		rows, e := d.Execute(ctx, b, browser.Command{Action: "extract", Document: o.Document}, "rows")
		require.NoError(t, e)
		require.Contains(t, rows.Text, "A | -7 | kg")
		diag, e := d.Execute(ctx, b, browser.Command{Action: "diagnostics", Document: o.Document}, "diagnostics")
		require.NoError(t, e)
		require.Contains(t, diag.Text, "1 dismissed dialogs")
		require.NotContains(t, diag.Text, site.URL)
		shot, e := d.Execute(ctx, b, browser.Command{Action: "capture", Document: o.Document}, "3")
		require.NoError(t, e)
		require.Greater(t, len(shot.PNG), 300)
		_, e = d.Execute(ctx, b, browser.Command{Action: "observe", Document: "wrong"}, "4")
		require.Error(t, e)
		require.Contains(t, o.Text, "frame/h2 Embedded")
		ref := regexp.MustCompile(`l[0-9a-f]{20}`).FindString(o.Text)
		require.NotEmpty(t, ref)
		follow := browser.Command{Action: "follow", Document: o.Document, Ref: ref}
		if id == "alice" {
			next, e := d.Execute(ctx, b, follow, "link")
			require.NoError(t, e)
			require.NotEqual(t, o.Document, next.Document)
			_, e = d.Execute(ctx, b, follow, "stale")
			require.ErrorIs(t, e, browser.Stale)
		} else {
			bottom, e := d.Execute(ctx, b, browser.Command{Action: "scroll", Document: o.Document, Values: []string{"down"}}, "scroll")
			require.NoError(t, e)
			require.Contains(t, bottom.Text, "final row")
			_, e = d.Execute(ctx, b, follow, "hidden")
			require.ErrorIs(t, e, browser.Stale)
		}
		if id == "bob" {
			_, e = d.Execute(ctx, b, browser.Command{Action: "open", URL: site.URL + "/redirect"}, "5")
			require.Error(t, e)
		}
	}
	require.Zero(t, denied.Load())
	require.Zero(t, posted.Load())
}
