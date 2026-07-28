package llm

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Context windows must be configurable from config.yaml (and therefore the
// settings UI), not only from environment variables: a Finder-launched desktop
// app has no shell environment, which previously left every unknown model
// pinned to the conservative 32k default.
func TestSetContextWindowOverridesPerModel(t *testing.T) {
	t.Cleanup(func() { SetContextWindowOverrides(nil, 0) })

	SetContextWindowOverrides(map[string]int{"x-ai/grok-4.5": 256_000}, 0)

	size, known := ContextSize("x-ai/grok-4.5")
	require.Equal(t, 256_000, size)
	require.True(t, known)
}

func TestSetContextWindowOverridesDefaultCatchAll(t *testing.T) {
	t.Cleanup(func() { SetContextWindowOverrides(nil, 0) })

	SetContextWindowOverrides(nil, 120_000)

	size, known := ContextSize("some/unlisted-model")
	require.Equal(t, 120_000, size)
	require.True(t, known)
}

// A configured override is the operator's explicit intent and outranks the
// built-in table.
func TestConfiguredOverrideBeatsBuiltInTable(t *testing.T) {
	t.Cleanup(func() { SetContextWindowOverrides(nil, 0) })

	builtIn, known := ContextSize("gpt-4o-mini")
	require.True(t, known)
	require.NotEqual(t, 64_000, builtIn)

	SetContextWindowOverrides(map[string]int{"gpt-4o-mini": 64_000}, 0)

	size, _ := ContextSize("gpt-4o-mini")
	require.Equal(t, 64_000, size)
}

func TestKnownModelStillWinsOverCatchAllDefault(t *testing.T) {
	t.Cleanup(func() { SetContextWindowOverrides(nil, 0) })

	SetContextWindowOverrides(nil, 8_000)

	size, known := ContextSize("gpt-4o-mini")
	require.Equal(t, 128_000, size, "a known model keeps its real window")
	require.True(t, known)
}

func TestClearingOverridesRestoresDefaults(t *testing.T) {
	SetContextWindowOverrides(map[string]int{"zzz/model": 99_000}, 0)
	SetContextWindowOverrides(nil, 0)

	size, known := ContextSize("zzz/model")
	require.Equal(t, 32_000, size)
	require.False(t, known)
}
