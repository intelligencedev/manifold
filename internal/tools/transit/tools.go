package transit

import (
	"context"
	"encoding/json"
	"fmt"

	transitdomain "manifold/internal/transit"
)

const systemUserID int64 = 0

const keyNamePattern = `^[A-Za-z0-9_./@-]+$`

var keyNameSchema = map[string]any{
	"type":        "string",
	"description": "Hierarchical Transit key. Use letters, numbers, _, ., /, @, and - only; avoid spaces and punctuation. Examples: project/demo/brief, objective/123/status.",
	"pattern":     keyNamePattern,
	"minLength":   1,
	"maxLength":   512,
	"examples":    []any{"project/demo/brief", "objective/123/status"},
}

type createTool struct{ service *transitdomain.Service }
type getTool struct{ service *transitdomain.Service }
type updateTool struct{ service *transitdomain.Service }
type deleteTool struct{ service *transitdomain.Service }
type searchTool struct{ service *transitdomain.Service }
type discoverTool struct{ service *transitdomain.Service }
type listKeysTool struct{ service *transitdomain.Service }
type listRecentTool struct{ service *transitdomain.Service }

func NewCreateTool(service *transitdomain.Service) *createTool { return &createTool{service: service} }
func NewGetTool(service *transitdomain.Service) *getTool       { return &getTool{service: service} }
func NewUpdateTool(service *transitdomain.Service) *updateTool { return &updateTool{service: service} }
func NewDeleteTool(service *transitdomain.Service) *deleteTool { return &deleteTool{service: service} }
func NewSearchTool(service *transitdomain.Service) *searchTool { return &searchTool{service: service} }
func NewDiscoverTool(service *transitdomain.Service) *discoverTool {
	return &discoverTool{service: service}
}
func NewListKeysTool(service *transitdomain.Service) *listKeysTool {
	return &listKeysTool{service: service}
}
func NewListRecentTool(service *transitdomain.Service) *listRecentTool {
	return &listRecentTool{service: service}
}

func (t *createTool) Name() string     { return "transit_create" }
func (t *getTool) Name() string        { return "transit_get" }
func (t *updateTool) Name() string     { return "transit_update" }
func (t *deleteTool) Name() string     { return "transit_delete" }
func (t *searchTool) Name() string     { return "transit_search" }
func (t *discoverTool) Name() string   { return "transit_discover" }
func (t *listKeysTool) Name() string   { return "transit_list_keys" }
func (t *listRecentTool) Name() string { return "transit_list_recent" }

func (t *discoverTool) HiddenFromSchemas() bool   { return true }
func (t *listRecentTool) HiddenFromSchemas() bool { return true }

func (t *createTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Create one or more Transit shared-memory records.",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"items"},
			"properties": map[string]any{
				"items": map[string]any{
					"type":        "array",
					"description": "Batch of records to create.",
					"items": map[string]any{
						"type":     "object",
						"required": []string{"keyName", "description", "value"},
						"properties": map[string]any{
							"keyName":     keyNameSchema,
							"description": map[string]any{"type": "string", "description": "Short human-readable summary of what this record stores."},
							"value":       map[string]any{"type": "string", "description": "Record payload (plain text, JSON, or base64 when base64=true)."},
							"base64":      map[string]any{"type": "boolean", "description": "Store value as base64-encoded binary data."},
							"embed":       map[string]any{"type": "boolean", "description": "Generate a vector embedding for semantic search."},
							"embedSource": map[string]any{"type": "string", "enum": []any{"value", "description"}, "description": "Field to embed when embed=true (value or description)."},
						},
					},
				},
			},
		},
	}
}

func (t *getTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Get Transit shared-memory records by key.",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"keys"},
			"properties": map[string]any{
				"keys": map[string]any{"type": "array", "description": "One or more Transit keys to fetch.", "items": keyNameSchema},
			},
		},
	}
}

func (t *updateTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Update the value for a Transit shared-memory record.",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"keyName", "value"},
			"properties": map[string]any{
				"keyName":     keyNameSchema,
				"value":       map[string]any{"type": "string", "description": "New record payload (plain text, JSON, or base64 when base64=true)."},
				"base64":      map[string]any{"type": "boolean", "description": "Interpret value as base64-encoded binary data."},
				"embed":       map[string]any{"type": "boolean", "description": "Refresh the vector embedding for semantic search."},
				"embedSource": map[string]any{"type": "string", "enum": []any{"value", "description"}, "description": "Field to embed when embed=true (value or description)."},
				"ifVersion":   map[string]any{"type": "integer", "description": "Optional optimistic concurrency check; fails if the stored version differs."},
			},
		},
	}
}

func (t *deleteTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Delete Transit shared-memory records by key.",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"keys"},
			"properties": map[string]any{
				"keys": map[string]any{"type": "array", "description": "One or more Transit keys to delete.", "items": keyNameSchema},
			},
		},
	}
}

func (t *searchTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Search Transit shared memory. Returns full records by default, or metadata only when include_value=false (replaces transit_discover).",
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"query"},
			"properties": map[string]any{
				"query":         map[string]any{"type": "string", "description": "Text or semantic query to search for."},
				"prefix":        map[string]any{"type": "string", "description": "Optional key prefix filter (e.g. project/demo/)."},
				"limit":         map[string]any{"type": "integer", "description": "Maximum number of hits to return."},
				"withinDays":    map[string]any{"type": "integer", "description": "Optional recency window in days."},
				"include_value": map[string]any{"type": "boolean", "description": "Include full record values (default true). Set false for metadata-only discovery."},
			},
		},
	}
}

func (t *discoverTool) JSONSchema() map[string]any {
	return searchSchema(t.Name(), "Search Transit shared memory and return metadata-only results.")
}

func (t *listKeysTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "List Transit keys, optionally filtered by prefix. Ordered by key by default, or by update time when sort=\"updated_at\" (replaces transit_list_recent).",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"prefix": map[string]any{"type": "string", "description": "Optional key prefix filter (e.g. project/demo/)."},
				"limit":  map[string]any{"type": "integer", "description": "Maximum number of keys to return."},
				"sort":   map[string]any{"type": "string", "enum": []any{"key", "updated_at"}, "description": "Sort order: \"key\" (default) or \"updated_at\" (most recently updated first)."},
			},
		},
	}
}

func (t *listRecentTool) JSONSchema() map[string]any {
	return listSchema(t.Name(), "List recent Transit keys ordered by update time.")
}

func searchSchema(name, description string) map[string]any {
	return map[string]any{
		"name":        name,
		"description": description,
		"parameters": map[string]any{
			"type":     "object",
			"required": []string{"query"},
			"properties": map[string]any{
				"query":      map[string]any{"type": "string", "description": "Text or semantic query to search for."},
				"prefix":     map[string]any{"type": "string", "description": "Optional key prefix filter."},
				"limit":      map[string]any{"type": "integer", "description": "Maximum number of hits to return."},
				"withinDays": map[string]any{"type": "integer", "description": "Optional recency window in days."},
			},
		},
	}
}

func listSchema(name, description string) map[string]any {
	return map[string]any{
		"name":        name,
		"description": description,
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"prefix": map[string]any{"type": "string", "description": "Optional key prefix filter."},
				"limit":  map[string]any{"type": "integer", "description": "Maximum number of keys to return."},
			},
		},
	}
}

func (t *createTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Items []transitdomain.CreateMemoryItem `json:"items"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	tenantID := currentTenantID(ctx)
	return t.service.CreateMemory(ctx, tenantID, tenantID, args.Items)
}

func (t *getTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Keys []string `json:"keys"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	return t.service.GetMemory(ctx, currentTenantID(ctx), args.Keys)
}

func (t *updateTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args transitdomain.UpdateMemoryRequest
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	tenantID := currentTenantID(ctx)
	return t.service.UpdateMemory(ctx, tenantID, tenantID, args)
}

func (t *deleteTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Keys []string `json:"keys"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if err := t.service.DeleteMemory(ctx, currentTenantID(ctx), args.Keys); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (t *searchTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		transitdomain.SearchRequest
		IncludeValue *bool `json:"include_value"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args.IncludeValue != nil && !*args.IncludeValue {
		return t.service.DiscoverMemories(ctx, currentTenantID(ctx), args.SearchRequest)
	}
	return t.service.SearchMemories(ctx, currentTenantID(ctx), args.SearchRequest)
}

func (t *discoverTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args transitdomain.SearchRequest
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	return t.service.DiscoverMemories(ctx, currentTenantID(ctx), args)
}

func (t *listKeysTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		transitdomain.ListRequest
		Sort string `json:"sort"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	switch args.Sort {
	case "", "key":
		return t.service.ListKeys(ctx, currentTenantID(ctx), args.ListRequest)
	case "updated_at":
		return t.service.ListRecent(ctx, currentTenantID(ctx), args.ListRequest)
	default:
		return nil, fmt.Errorf("invalid sort %q: use \"key\" or \"updated_at\"", args.Sort)
	}
}

func (t *listRecentTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args transitdomain.ListRequest
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	return t.service.ListRecent(ctx, currentTenantID(ctx), args)
}

// currentTenantID names the single local owner of transit records.
func currentTenantID(context.Context) int64 {
	return systemUserID
}
