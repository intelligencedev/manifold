package agentd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/observability"
)

func TestRuntimeDiagnosticsWithoutExporter(t *testing.T) {
	level := zerolog.GlobalLevel()
	t.Cleanup(func() { zerolog.SetGlobalLevel(level) })
	t.Cleanup(observability.CloseLogger)
	for _, failed := range []bool{false, true} {
		cfg := &config.Config{LogPath: filepath.Join(t.TempDir(), "runtime.log")}
		stop := startDiagnostics(t.Context(), cfg)
		if failed {
			stopDiagnosticsOnError(stop)
		} else {
			log.Info().Str("token", "fake-private-token").Msg("agentd listening")
			s := &Server{stopDiagnostics: stop}
			require.NoError(t, s.Shutdown(t.Context()))
			require.NoError(t, s.Shutdown(t.Context()))
		}
		// A stale file destination must not receive messages after teardown.
		log.Info().Msg("agentd listening")
		data, err := os.ReadFile(cfg.LogPath)
		require.NoError(t, err)
		require.NotContains(t, string(data), "fake-private-token")
		require.Equal(t, 1, bytes.Count(data, []byte{'\n'}))
		var entry struct{ Event string }
		require.NoError(t, json.Unmarshal(data, &entry))
		if failed {
			require.Equal(t, "app.start.failed", entry.Event)
		} else {
			require.Equal(t, "runtime.listening", entry.Event)
		}
	}
}
