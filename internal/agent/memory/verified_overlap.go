package memory

import (
	"encoding/json"
	"strings"
)

const verifiedHeader = "## Verified Build Checks\n\n"

// Offsets come from the trusted renderer. Arbitrary text in a memory or a tool
// response cannot introduce a verified check.
type verifiedProjection struct {
	sourceID, digest, call, run, tool, gate, line string
	start                                         int
}

func compactVerifiedChecks(section string, projections []verifiedProjection, passages []RenderedPassage) (string, int) {
	if len(projections) == 0 || len(passages) == 0 {
		return section, 0
	}
	// A provider can reuse call IDs across runs. A visible reference must
	// resolve to one tool message even when several sessions are retrieved.
	owners := make(map[string]string)
	remember := func(call, id string) {
		if old, exists := owners[call]; exists && old != id {
			owners[call] = ""
		} else {
			owners[call] = id
		}
	}
	for _, v := range projections {
		remember(v.call, v.sourceID)
	}
	sources := make(map[string]RenderedPassage, len(passages))
	for _, p := range passages {
		if p.ToolCallID != "" {
			remember(p.ToolCallID, p.ID)
		}
		if p.ID != "" && p.ToolDigest != "" {
			sources[p.ID] = p
		}
	}
	var result strings.Builder
	end, count := 0, 0
	for _, v := range projections {
		p, ok := sources[v.sourceID]
		if !ok || owners[v.call] != v.sourceID || p.ToolCallID != v.call || p.ToolDigest != v.digest {
			continue
		}
		if v.start < end || v.start > len(section) || !strings.HasPrefix(section[v.start:], v.line) {
			continue
		}
		// The verbatim tool excerpt supplies the project, ref, revision and
		// repository. Keep the gate binding and the verifier's run provenance.
		link, _ := json.Marshal(struct {
			Gate string `json:"verified_gate"`
			Tool string `json:"tool"`
			Run  string `json:"run_id"`
			Call string `json:"tool_id"`
		}{v.gate, v.tool, v.run, v.call})
		result.WriteString(section[end:v.start])
		result.Write(link)
		end = v.start + len(v.line)
		count++
	}
	if count == 0 {
		return section, 0
	}
	result.WriteString(section[end:])
	return result.String(), count
}
