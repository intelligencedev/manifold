package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/persistence/databases"
)

func TestFetchToolCall(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><head><title>Guide</title></head><body><p>agent " + r.UserAgent() + "</p></body></html>"))
	})
	mux.Handle("GET /hop", http.RedirectHandler("/hop2", http.StatusFound))
	mux.Handle("GET /hop2", http.RedirectHandler("/page", http.StatusFound))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	search := databases.NewMemorySearch()
	tool := NewFetchTool(search)
	call := func(args map[string]any) map[string]any {
		t.Helper()
		raw, err := json.Marshal(args)
		require.NoError(t, err)
		result, err := tool.Call(t.Context(), raw)
		require.NoError(t, err)
		return result.(map[string]any)
	}

	page := server.URL + "/page"
	single := call(map[string]any{"url": page, "index": false, "user_agent": "probe/1", "prefer_readable": true})
	require.Equal(t, true, single["ok"], single)
	require.Equal(t, "Guide", single["title"])
	require.Contains(t, single["markdown"], "agent probe/1")
	_, indexed, err := search.GetByID(t.Context(), page)
	require.NoError(t, err)
	require.False(t, indexed, "index=false leaves the search index alone")

	refused := call(map[string]any{"url": server.URL + "/hop", "index": false, "max_redirects": 1})
	require.Equal(t, false, refused["ok"])
	require.Contains(t, refused["error"], "redirect")

	many := call(map[string]any{"urls": []string{server.URL + "/hop", "ftp://example.invalid/x"}, "concurrent": 100, "prefer_readable": true})
	results := many["results"].([]fetchToolResult)
	require.Len(t, results, 2)
	require.True(t, results[0].OK)
	require.Equal(t, page, results[0].FinalURL)
	require.False(t, results[1].OK, "one bad URL does not fail the others")
	doc, indexed, err := search.GetByID(t.Context(), page)
	require.NoError(t, err)
	require.True(t, indexed)
	require.Equal(t, "Guide", doc.Metadata["title"])

	require.Equal(t, "missing url(s)", call(nil)["error"])
	_, err = tool.Call(t.Context(), json.RawMessage(`[]`))
	require.Error(t, err)
}

// A page that failed once must be asked for again, and a result stored by an
// older version with a failure status must not come back as a success.
func TestFetchToolDoesNotKeepErrorPages(t *testing.T) {
	t.Parallel()
	var healthy atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		if !healthy.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("down for maintenance"))
			return
		}
		_, _ = w.Write([]byte("release notes"))
	}))
	t.Cleanup(server.Close)
	search := databases.NewMemorySearch()
	tool := NewFetchTool(search)
	fetch := func() map[string]any {
		t.Helper()
		result, err := tool.Call(t.Context(), json.RawMessage(`{"url":"`+server.URL+`"}`))
		require.NoError(t, err)
		return result.(map[string]any)
	}
	require.Equal(t, http.StatusServiceUnavailable, fetch()["status"])
	require.Equal(t, http.StatusServiceUnavailable, fetch()["status"], "the failure is not remembered as a success")
	require.NoError(t, search.Index(t.Context(), server.URL, "down for maintenance", map[string]string{"status": "503"}))
	healthy.Store(true)
	got := fetch()
	require.Equal(t, http.StatusOK, got["status"])
	require.Contains(t, got["markdown"], "release notes")
	require.Contains(t, fetch()["markdown"], "release notes")
}
