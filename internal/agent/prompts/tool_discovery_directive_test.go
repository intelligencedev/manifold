package prompts

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The directive rides in the user turn rather than the system prompt so the
// stable system prefix stays byte-identical and provider prompt caches keep
// hitting.
func TestToolDiscoveryUserDirectiveIsDelimitedAndActionable(t *testing.T) {
	directive := ToolDiscoveryUserDirective()

	require.NotEmpty(t, directive)
	require.Contains(t, directive, "[tool_discovery_directive]")
	require.Contains(t, directive, "[/tool_discovery_directive]")
	require.Contains(t, directive, "tool_search")
	require.Contains(t, strings.ToLower(directive), "before")
}

func TestToolDiscoveryUserDirectiveHonorsOverride(t *testing.T) {
	directive := ToolDiscoveryUserDirective(InstructionOverrides{
		ToolDiscoveryDirective: "[tool_discovery_directive]\ncustom rule\n[/tool_discovery_directive]",
	})
	require.Contains(t, directive, "custom rule")
	require.NotContains(t, directive, "tool_search")
}

// Appending twice must not duplicate the block, mirroring the Ensure* helpers.
func TestEnsureToolDiscoveryDirectiveIsIdempotent(t *testing.T) {
	once := EnsureToolDiscoveryDirective("")
	twice := EnsureToolDiscoveryDirective(once)
	require.Equal(t, once, twice)
	require.Equal(t, 1, strings.Count(twice, "[tool_discovery_directive]"))
}

func TestEnsureToolDiscoveryDirectiveKeepsExistingContext(t *testing.T) {
	existing := "[specialists]\ncatalog\n[/specialists]"
	combined := EnsureToolDiscoveryDirective(existing)
	require.Contains(t, combined, "catalog")
	require.Contains(t, combined, "[tool_discovery_directive]")
}

// The discovery guidance is split across two blocks that reach the model on the
// same request. Deduplicating them is only safe if every rule still has exactly
// one home, so assert both halves of that: nothing lost, nothing said twice.
func TestToolDiscoveryGuidanceIsCompleteAndUnduplicated(t *testing.T) {
	system := EnsureToolDiscoveryInstructions("")
	directive := ToolDiscoveryUserDirective()
	combined := strings.ToLower(system + "\n" + directive)

	// Every rule the pair is responsible for, regardless of which block owns it.
	for name, probe := range map[string]string{
		"loaded tools are callable now":       "call those directly",
		"loaded tools carry full schemas":     "each with its full schema",
		"unloaded tools need a search":        "not loaded and are not callable yet",
		"do not re-search a loaded tool":      "never call tool_search for a tool that is already in your tool list",
		"search by capability":                "pass a capability description",
		"exact names come from the catalog":   "[available_tools]",
		"search returns the schema":           "returns each match's description and schema",
		"loaded tools persist for the run":    "stays callable for the rest of the run",
		"direct answer for sufficient input":  "answer directly when the supplied information is sufficient",
		"search for missing capability":       "if the needed capability is missing, call tool_search",
		"search before reporting unavailable": "before reporting that a needed capability is unavailable",
	} {
		if !strings.Contains(combined, probe) {
			t.Fatalf("discovery guidance lost the %q rule (probe %q missing from both blocks)", name, probe)
		}
	}

	// Standing rules belong to the system block; the directive is the per-turn
	// procedure only. A rule in both is the drift hazard this split exists to
	// avoid.
	for name, probe := range map[string]string{
		"loaded tools persist for the run": "rest of the run",
		"the catalog holds unloaded tools": "[available_tools]",
	} {
		if strings.Contains(strings.ToLower(directive), probe) {
			t.Fatalf("standing rule %q leaked into the per-turn directive; it already lives in the system block", name)
		}
	}

	// The converse: the per-turn procedure belongs to the directive alone.
	for name, probe := range map[string]string{
		"search before reporting unavailable": "before reporting that a needed capability is unavailable",
		"direct answer for sufficient input":  "answer directly when the supplied information is sufficient",
	} {
		if strings.Contains(strings.ToLower(system), probe) {
			t.Fatalf("per-turn rule %q leaked into the system block; it already lives in the directive", name)
		}
	}
}

// The per-turn directive earns its place by being short enough to stay salient
// next to the request. Guard against it drifting back into a second rulebook.
func TestToolDiscoveryDirectiveStaysShort(t *testing.T) {
	directive := ToolDiscoveryUserDirective()
	rules := 0
	for _, line := range strings.Split(directive, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "- ") {
			rules++
		}
	}
	if rules == 0 || rules > 4 {
		t.Fatalf("per-turn directive has %d rules, want 1-4; longer belongs in the system block", rules)
	}
}
