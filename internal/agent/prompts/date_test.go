package prompts

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
)

func TestEnsureCurrentDate(t *testing.T) {
	t.Parallel()

	before := time.Now()
	prompt := EnsureCurrentDate("instructions")
	after := time.Now()
	require.True(t, strings.Contains(prompt, "Current date: "+before.Format(time.DateOnly)) ||
		strings.Contains(prompt, "Current date: "+after.Format(time.DateOnly)))
	require.Contains(t, prompt, "Timezone: ")
	require.True(t, strings.HasPrefix(prompt, "instructions\n\n"))
}

func TestCurrentDateUsesLocalCalendarAndRefreshesInPlace(t *testing.T) {
	t.Parallel()

	// The host's local calendar can differ from UTC near midnight.
	before := time.Date(2026, time.November, 8, 23, 59, 0, 0, time.FixedZone("CST", -6*60*60))
	after := before.Add(2 * time.Minute)
	section := "[current_date]\nCurrent date: 2026-11-08\nTimezone: CST (UTC-06:00)\n[/current_date]"
	for _, base := range []string{"", "base instructions"} {
		t.Run(base, func(t *testing.T) {
			prompt := ensureCurrentDate(base, before)
			require.Equal(t, combinePromptSections(base, section), prompt)
			require.Equal(t, prompt, ensureCurrentDate(prompt, before.Add(30*time.Second)))

			// Catalogs and instructions must keep their original order and bytes.
			prompt += "\n\n[available_tools]\nlookup\n[/available_tools]"
			refreshed := ensureCurrentDate(prompt, after)
			require.Equal(t, strings.Replace(prompt, "2026-11-08", "2026-11-09", 1), refreshed)
			require.Equal(t, 1, strings.Count(refreshed, currentDateOpen))
		})
	}
}

func TestDefaultSystemPromptIncludesDateWithOverrides(t *testing.T) {
	t.Parallel()

	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		for _, base := range []string{"", "Custom base at {{workdir}}."} {
			prompt := DefaultSystemPromptForMode("/project", mode, "Specialist instructions.", InstructionOverrides{BaseSystem: base})
			require.Equal(t, 1, strings.Count(prompt, currentDateOpen))
			require.Contains(t, prompt, "Current date: ")
			require.Contains(t, prompt, "Specialist instructions.")
			if base != "" {
				require.True(t, strings.HasPrefix(prompt, "Custom base at /project.\n\nSpecialist instructions."))
			}
		}
	}
	// Settings defaults must stay portable rather than saving today's date.
	require.NotContains(t, DefaultInstructionBlocks().BaseSystem, currentDateOpen)
}
