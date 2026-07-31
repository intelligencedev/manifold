package defaultprompt

import (
	"strings"
	"testing"
)

// The role prompt composes with the [rules], [web_search], [html_rendering],
// [request_info], [tool_discovery], and [available_tools] blocks on every
// orchestrator run. Any rule restated here has two copies reaching the model on
// the same request, and a future edit to one silently contradicts the other —
// the drift this file was deduplicated to remove in 1.1.
func TestContentDoesNotRestateComposableBlocks(t *testing.T) {
	t.Parallel()

	lower := strings.ToLower(Content)
	for topic, probe := range map[string]string{
		"tool discovery mechanics":  "tool_search",
		"request_info policy":       "request_info",
		"web source selection":      "primary source",
		"web fetch discipline":      "titles/snippets",
		"HTML emission mechanics":   "raw html",
		"shell feature prohibition": "pipeline",
		"path confinement":          "absolute path",
		"loaded tool inventory":     "file_read",
	} {
		if strings.Contains(lower, strings.ToLower(probe)) {
			t.Errorf("role prompt restates %s (%q); that rule lives in a composable block", topic, probe)
		}
	}
}

// The role prompt defers to the bracketed blocks by reference, so it must keep
// telling the model those sections are authoritative.
func TestContentPointsAtTheComposableBlocks(t *testing.T) {
	t.Parallel()

	if !strings.Contains(Content, "bracketed sections") {
		t.Fatal("role prompt lost its pointer to the standing-rule blocks")
	}
}
