package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"manifold/internal/observability"
	"manifold/internal/tools"
)

type promoter interface {
	canDiscover(name string) bool
	Promote(names []string) []string
	IsActive(name string) bool
	ResolveToolName(name string) string
}

type searchTool struct {
	index    *ToolIndex
	registry promoter
}

type searchToolInput struct {
	Query string   `json:"query"`
	Names []string `json:"names"`
}

// searchToolResult carries the full definition of a discovered tool. The system
// prompt publishes discoverable tools by name only, so this result is where the
// model first sees the description and schema it needs to build a call.
type searchToolResult struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"schema,omitempty"`
	Reason      string         `json:"reason,omitempty"`
	Score       float64        `json:"score,omitempty"`
	Loaded      bool           `json:"loaded"`
}

func NewSearchTool(index *ToolIndex, registry promoter) tools.Tool {
	return &searchTool{index: index, registry: registry}
}

func (t *searchTool) Name() string { return "tool_search" }

func (t *searchTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Provide a nonempty query or names array. Search by capability or load exact tool names. Call loaded tools directly. If loaded=false for a capability match, request its exact name once.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "Natural-language description of the capability you need, such as 'read files', 'fetch a web page', or 'call another agent'.",
				},
				"names": map[string]any{
					"type":        "array",
					"description": "Exact tool names to load directly if you already know them.",
					"items":       map[string]any{"type": "string"},
				},
			},
		},
	}
}

func (t *searchTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var input searchToolInput
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
	}
	// Exact requests have priority. Keep the index's relevance order so
	// broad searches cannot fill the registry alphabetically.
	resultsByName := map[string]ToolSearchResult{}
	var names []string
	add := func(result ToolSearchResult) {
		if !t.registry.canDiscover(result.Name) {
			return
		}
		if _, seen := resultsByName[result.Name]; seen {
			return
		}
		names = append(names, result.Name)
		resultsByName[result.Name] = result
	}
	valid := false
	for _, name := range input.Names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		valid = true
		if result, ok := t.index.Lookup(t.registry.ResolveToolName(name)); ok {
			add(result)
		}
	}
	exact := len(names)
	if query := strings.TrimSpace(input.Query); query != "" {
		valid = true
		matches := t.index.Search(query, 10)
		for _, match := range matches {
			add(match)
		}
		observability.LoggerWithTrace(ctx).Info().Str("query", query).Int("matches", len(matches)).Msg("tool_search_query")
	}
	if !valid {
		return nil, errors.New(`tool_search requires a nonempty query or names, e.g. {"query":"open a browser tab"} or {"names":["web_fetch"]}. Call an already loaded tool directly.`)
	}
	// Keep lower-ranked candidates visible while reserving slots for follow-ups.
	t.registry.Promote(names[:min(len(names), exact+3)])
	out := make([]searchToolResult, 0, len(names))
	for i, name := range names {
		result := resultsByName[name]
		loaded := t.registry.IsActive(name)
		reason := ""
		if !loaded {
			if i < exact+3 {
				reason = "Discovery limit reached. Use a loaded alternative or report this limitation. Repeating the search will not load this tool."
			} else {
				reason = "Request this tool by exact name to load it."
			}
		}
		out = append(out, searchToolResult{
			Reason:      reason,
			Name:        result.Name,
			Description: result.Description,
			Schema:      result.Parameters,
			Score:       result.Score,
			Loaded:      loaded,
		})
	}
	return out, nil
}
