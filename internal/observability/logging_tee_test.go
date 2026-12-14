package observability

import (
	"bytes"
	"io"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// resetLoggerGlobals clears package-level logger state so each test starts clean.
func resetLoggerGlobals(t *testing.T, console io.Writer) {
	t.Helper()
	level := zerolog.GlobalLevel()
	CloseLogger()
	oldConsole, oldFallback := outputs.console, outputs.fallback
	outputs.console, outputs.fallback = console, io.Discard
	t.Cleanup(func() {
		CloseLogger()
		outputs.console, outputs.fallback = oldConsole, oldFallback
		zerolog.SetGlobalLevel(level)
	})
}

// The MANIFOLD_LOG_STDOUT console tee must keep working even after a component
// registers its own side-channel writer via AddLogWriter (as app init does).
func TestConsoleTeeSurvivesAddLogWriter(t *testing.T) {
	var console bytes.Buffer
	resetLoggerGlobals(t, &console)
	t.Setenv(EnvLogStdout, "1")

	logFile := filepath.Join(t.TempDir(), "manifold.log")
	InitLogger(logFile, "info")

	// A later subsystem attaches its own side writer (matches app_init_services).
	AddLogWriter(&bytes.Buffer{})

	log.Info().Msg("agentd listening")

	if !bytes.Contains(console.Bytes(), []byte("runtime.listening")) {
		t.Fatalf("console tee lost after AddLogWriter; console got: %q", console.String())
	}
}
