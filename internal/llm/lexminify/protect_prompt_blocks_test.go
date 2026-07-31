package lexminify

import (
	"strings"
	"testing"
)

// The system prompt is in DefaultZones, and enabling lexminify defaults to the
// most aggressive level. Before these spans were protected, L4 clipped
// mcp__slack__send_message to mcp__slack__send_msg and L5 clipped
// [available_tools] to [avl_tls] — a tool_search call by exact name against
// either is a call that cannot resolve.
func TestMinifyPreservesPublishedToolNames(t *testing.T) {
	t.Parallel()

	in := "[available_tools]\nLoad one by passing its exact name to tool_search, then call it.\nmcp__slack__send_message, web_fetch, pulse\n[/available_tools]"
	for level := 1; level <= L5Aggressive; level++ {
		out := MinifyString(in, level)
		for _, want := range []string{
			"[available_tools]",
			"[/available_tools]",
			"mcp__slack__send_message",
			"web_fetch",
			"pulse",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("L%d lost %q:\n%s", level, want, out)
			}
		}
	}
}

// The skill catalog is the ambient trigger surface: kebab-case names, skill_ids,
// and the descriptions the model matches tasks against. A clipped name is a
// skill_read that cannot resolve; a clipped description is a skill that stops
// triggering.
func TestMinifyPreservesPublishedSkillCatalog(t *testing.T) {
	t.Parallel()

	in := "[available_skills]\nSkills you can apply.\n- wiki-builder: Build project wikis from repositories (skill_id: project/wiki-builder)\n[/available_skills]"
	for level := 1; level <= L5Aggressive; level++ {
		out := MinifyString(in, level)
		for _, want := range []string{
			"[available_skills]",
			"[/available_skills]",
			"wiki-builder: Build project wikis from repositories",
			"skill_id: project/wiki-builder",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("L%d lost %q:\n%s", level, want, out)
			}
		}
	}
}

// Instruction blocks name their tools inline, and those mentions have to
// resolve as well as the catalog entries do.
func TestMinifyPreservesInlineToolNamesAndBlockMarkers(t *testing.T) {
	t.Parallel()

	in := "[tool_discovery]\n- Call tool_search when a capability you need is not covered by a loaded tool.\n[/tool_discovery]"
	for level := 1; level <= L5Aggressive; level++ {
		out := MinifyString(in, level)
		for _, want := range []string{"[tool_discovery]", "[/tool_discovery]", "tool_search"} {
			if !strings.Contains(out, want) {
				t.Fatalf("L%d lost %q:\n%s", level, want, out)
			}
		}
	}
}
