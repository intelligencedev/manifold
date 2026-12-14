package observability

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoggingSanitizesBeforeFanout(t *testing.T) {
	var console, side bytes.Buffer
	resetLoggerGlobals(t, &console)
	t.Setenv(EnvLogStdout, "1")
	path := filepath.Join(t.TempDir(), "log")
	InitLogger(path, "info")
	AddLogWriter(&side)
	log.Error().Err(errors.New("https://private.invalid/?token=fixture-secret")).Str("site", "fixture-secret").Str("tab", "fixture-secret").Str("receipt", "fixture-secret").Str("pairing", "fixture-secret").Interface("nested", map[string]string{"prompt": "fixture-secret"}).Msg("provider rejected fixture-secret\nsecond line")
	file, err := os.ReadFile(path)
	require.NoError(t, err)
	for _, sink := range [][]byte{file, console.Bytes(), side.Bytes()} {
		assert.NotEmpty(t, sink)
		assert.NotContains(t, string(sink), "fixture-secret")
		assert.NotContains(t, string(sink), "private.invalid")
		assert.Equal(t, 1, bytes.Count(sink, []byte("\n")))
	}
	assert.Equal(t, file, side.Bytes())
	assert.Equal(t, file, console.Bytes())
}

func TestMissingLogFileDoesNotEchoPath(t *testing.T) {
	resetLoggerGlobals(t, io.Discard)
	var side bytes.Buffer
	InitLogger(filepath.Join(t.TempDir(), "fixture-secret", "log"), "warn")
	AddLogWriter(&side)
	log.Warn().Msg("fixture-secret")
	assert.NotContains(t, side.String(), "fixture-secret")
	assert.Contains(t, side.String(), "log_unavailable")
}

func TestFileFailureStatusClearsAfterRecovery(t *testing.T) {
	resetLoggerGlobals(t, io.Discard)
	path := filepath.Join(t.TempDir(), "log")
	InitLogger(path, "info")
	require.False(t, LogFileUnavailable())
	require.NoError(t, outputs.file.Close())
	log.Warn().Msg("fixture-secret")
	require.True(t, LogFileUnavailable())
	InitLogger(path, "info")
	require.False(t, LogFileUnavailable())
}
