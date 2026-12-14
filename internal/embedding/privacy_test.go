package embedding

import (
	"manifold/internal/config"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivateEmbeddingFailures(t *testing.T) {
	var redirected atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/elsewhere", 307)
		case "/elsewhere":
			redirected.Store(true)
		case "/invalid":
			w.Write([]byte("private-marker"))
		case "/empty":
			w.Write([]byte(`{"data":[{"embedding":[]}]}`))
		case "/error":
			http.Error(w, "private-marker", 401)
		}
	}))
	defer srv.Close()
	for _, path := range []string{"/error", "/invalid", "/empty", "/redirect"} {
		t.Run(path, func(t *testing.T) {
			_, err := EmbedText(t.Context(), config.EmbeddingConfig{Enabled: true, BaseURL: srv.URL, Path: path, Model: "model"}, []string{"private-marker"})
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private-marker")
			require.False(t, redirected.Load())
		})
	}
}
