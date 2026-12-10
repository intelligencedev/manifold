package memory

import (
	"strings"
	"testing"
)

func TestVerifiedOverlapRequiresUnambiguousPersistedSource(t *testing.T) {
	const full = "project, revision, repository and verified result"
	const prefix = "other memory\n"
	v := verifiedProjection{sourceID: "stored", digest: "sha", call: "call", run: "run", tool: "code_qa_run", gate: "build", line: full, start: len(prefix)}
	p := RenderedPassage{ID: "stored", ToolCallID: "call", ToolDigest: "sha"}
	section := prefix + full
	for _, tc := range []struct {
		name     string
		passages []RenderedPassage
		count    int
	}{
		{"complete", []RenderedPassage{p}, 1},
		{"same text independent message", []RenderedPassage{{ID: "other", ToolCallID: "call", ToolDigest: "sha"}}, 0},
		{"changed payload", []RenderedPassage{{ID: p.ID, ToolCallID: "call", ToolDigest: "new"}}, 0},
		{"different call", []RenderedPassage{{ID: p.ID, ToolCallID: "other", ToolDigest: "sha"}}, 0},
		{"clipped", []RenderedPassage{{ID: p.ID, ToolCallID: "call"}}, 0},
		{"reused call ID", []RenderedPassage{p, {ID: "other", ToolCallID: "call"}}, 0},
		{"omitted", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, n := compactVerifiedChecks(section, []verifiedProjection{v}, tc.passages)
			if n != tc.count || n == 0 && got != section || n == 1 && (!strings.HasPrefix(got, prefix) || !strings.Contains(got, `"run_id":"run"`)) {
				t.Fatalf("count=%d, section=%q", n, got)
			}
		})
	}
}
