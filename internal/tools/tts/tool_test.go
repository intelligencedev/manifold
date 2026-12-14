package tts

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"manifold/internal/config"
	"manifold/internal/sandbox"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestToolDestination(t *testing.T) {
	t.Chdir(t.TempDir())
	custom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unrelated credential")
		}
		if r.URL.Path != "/v1/audio/speech" {
			t.Error("wrong speech path")
		}
		w.Header().Set("X-Sample-Rate", "24000")
		w.Write([]byte{1, 2, 3, 4})
	}))
	defer custom.Close()
	cfg := config.Config{Workdir: t.TempDir(), TTS: config.TTSConfig{BaseURL: custom.URL + "/v1"}}
	cfg.LLMClient.OpenAI.APIKey = "unrelated"
	tool := New(cfg, custom.Client())
	require.Equal(t, "text_to_speech", tool.Name())
	require.NotEmpty(t, tool.JSONSchema())
	project := t.TempDir()
	ctx := sandbox.WithAuthorizedRoot(context.Background(), project)
	var last string
	for range 2 {
		out, err := tool.Call(ctx, json.RawMessage(`{"text":"sample"}`))
		require.NoError(t, err)
		path := out.(map[string]any)["file_path"].(string)
		require.NotEqual(t, last, path)
		last = path
		data, err := os.ReadFile(filepath.Join(project, path))
		require.NoError(t, err)
		require.Len(t, data, 48)
		require.EqualValues(t, 24000, binary.LittleEndian.Uint32(data[24:]))
		if runtime.GOOS != "windows" {
			info, err := os.Stat(filepath.Join(project, path))
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0600), info.Mode().Perm())
		}
	}
}
func TestToolResponsePrivacy(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, status := range []int{302, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirect" {
					t.Error("followed redirect")
					return
				}
				w.Header().Set("Location", "/redirect")
				http.Error(w, "private-marker", status)
			}))
			defer srv.Close()
			tool := New(config.Config{Workdir: t.TempDir(), TTS: config.TTSConfig{BaseURL: srv.URL}}, srv.Client())
			_, err := tool.Call(t.Context(), json.RawMessage(`{"text":"hello"}`))
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private-marker")
		})
	}
}
func TestRendererStopsOnError(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"stream", "empty", "short", "failure", "cancel", "rate", "escape"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			other := t.TempDir()
			if scenario == "escape" {
				if err := os.Symlink(other, filepath.Join(dir, "tmp")); err != nil {
					t.Skip("symlink unavailable")
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var chunks [][]byte
			ctx = WithStreamChunkCallback(ctx, func(b []byte) { chunks = append(chunks, b) })
			tool := NewRenderer(dir, func(ctx context.Context, text, model, voice string, emit func(int, []byte) error) error {
				require.Equal(t, "test", text)
				if scenario == "empty" {
					return nil
				}
				if scenario == "short" {
					return emit(16000, []byte{0})
				}
				if err := emit(16000, []byte{1, 2}); err != nil {
					return err
				}
				switch scenario {
				case "rate":
					return emit(8000, []byte{1, 2})
				case "failure":
					return errors.New("private-marker")
				case "cancel":
					cancel()
				}
				return nil
			})
			_, err := tool.Call(ctx, json.RawMessage(`{"text":"test","stream":true}`))
			if scenario == "stream" {
				require.NoError(t, err)
				require.Equal(t, [][]byte{{1, 2}}, chunks)
				return
			}
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private-marker")
			files, _ := filepath.Glob(filepath.Join(dir, "tmp", "*"))
			require.Empty(t, files)
		})
	}
}
