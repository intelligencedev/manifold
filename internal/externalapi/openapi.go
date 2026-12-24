package externalapi

import (
	"encoding/json"
	"net/http"

	"manifold/internal/externalaccess"
)

// Operation describes one versioned external REST endpoint for routing and OpenAPI 3.1.1 generation.
type Operation struct {
	ID          string
	Method      string
	Path        string
	Summary     string
	Permission  externalaccess.Permission
	Mutating    bool
	Idempotent  bool
	PathParams  []string
	RequestRef  string
	ResponseRef string
}

var v1Operations = []Operation{
	{
		ID:          "status.read",
		Method:      http.MethodGet,
		Path:        "/api/v1/status",
		Summary:     "Read Manifold operational health and active database generation.",
		Permission:  externalaccess.PermStatusRead,
		ResponseRef: "Status",
	},
	{
		ID:          "capabilities.read",
		Method:      http.MethodGet,
		Path:        "/api/v1/capabilities",
		Summary:     "Read the authenticated token's effective permissions and resource grants.",
		ResponseRef: "Capabilities",
	},
	{
		ID:          "agents.list",
		Method:      http.MethodGet,
		Path:        "/api/v1/agents",
		Summary:     "List authorized Manifold agents (safe metadata projection).",
		Permission:  externalaccess.PermAgentsRead,
		ResponseRef: "AgentList",
	},
	{
		ID:          "agents.get",
		Method:      http.MethodGet,
		Path:        "/api/v1/agents/{name}",
		Summary:     "Inspect one authorized Manifold agent.",
		Permission:  externalaccess.PermAgentsRead,
		PathParams:  []string{"name"},
		ResponseRef: "AgentDetail",
	},
	{
		ID:          "projects.list",
		Method:      http.MethodGet,
		Path:        "/api/v1/projects",
		Summary:     "List authorized Manifold projects (omitting host filesystem paths).",
		Permission:  externalaccess.PermProjectsRead,
		ResponseRef: "ProjectList",
	},
	{
		ID:          "pricing.get",
		Method:      http.MethodGet,
		Path:        "/api/v1/settings/pricing",
		Summary:     "Read revisioned model pricing rules.",
		Permission:  externalaccess.PermPricingRead,
		ResponseRef: "PricingState",
	},
	{
		ID:          "pricing.validate",
		Method:      http.MethodPost,
		Path:        "/api/v1/settings/pricing/validate",
		Summary:     "Validate candidate model pricing rules with zero side effects.",
		Permission:  externalaccess.PermPricingWrite,
		RequestRef:  "PricingValidationInput",
		ResponseRef: "PricingValidationResult",
	},
	{
		ID:          "pricing.update",
		Method:      http.MethodPut,
		Path:        "/api/v1/settings/pricing",
		Summary:     "Update model pricing rules with optimistic revision check and idempotency key.",
		Permission:  externalaccess.PermPricingWrite,
		Mutating:    true,
		Idempotent:  true,
		RequestRef:  "PricingUpdateInput",
		ResponseRef: "PricingState",
	},
	// M3 & M4: Constrained durable execution, sessions, clarifications, and approval polling
	{ID: "runs.start", Method: http.MethodPost, Path: "/api/v1/runs", Summary: "Start a constrained durable agent or team run.", Permission: externalaccess.PermRunsCreate, Mutating: true, Idempotent: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "runs.list", Method: http.MethodGet, Path: "/api/v1/runs", Summary: "List durable runs owned by the authenticated token.", Permission: externalaccess.PermRunsRead, ResponseRef: "GenericObject"},
	{ID: "runs.get", Method: http.MethodGet, Path: "/api/v1/runs/{id}", Summary: "Inspect one externally owned durable run.", Permission: externalaccess.PermRunsRead, PathParams: []string{"id"}, ResponseRef: "GenericObject"},
	{ID: "runs.events", Method: http.MethodGet, Path: "/api/v1/runs/{id}/events", Summary: "List redacted event summaries for an owned run.", Permission: externalaccess.PermRunsRead, PathParams: []string{"id"}, ResponseRef: "GenericObject"},
	{ID: "runs.wait", Method: http.MethodPost, Path: "/api/v1/runs/{id}/wait", Summary: "Wait bounded time for an owned run to settle or pause.", Permission: externalaccess.PermRunsRead, PathParams: []string{"id"}, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "runs.cancel", Method: http.MethodPost, Path: "/api/v1/runs/{id}/cancel", Summary: "Cancel an owned durable run.", Permission: externalaccess.PermRunsCancel, Mutating: true, PathParams: []string{"id"}, ResponseRef: "GenericObject"},
	{ID: "runs.answer_clarification", Method: http.MethodPost, Path: "/api/v1/runs/{id}/clarifications/{request_id}", Summary: "Answer a pending non-security clarification prompt on an owned run.", Permission: externalaccess.PermRunsCreate, Mutating: true, PathParams: []string{"id", "request_id"}, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "sessions.list", Method: http.MethodGet, Path: "/api/v1/sessions", Summary: "List chat sessions owned by the authenticated token.", Permission: externalaccess.PermSessionsRead, ResponseRef: "GenericObject"},
	{ID: "sessions.messages", Method: http.MethodGet, Path: "/api/v1/sessions/{id}/messages", Summary: "Read messages from a token-owned session.", Permission: externalaccess.PermSessionsRead, PathParams: []string{"id"}, ResponseRef: "GenericObject"},
	{ID: "approvals.get", Method: http.MethodGet, Path: "/api/v1/approvals/{id}", Summary: "Poll status and receipt of a caller-initiated desktop approval transaction.", PathParams: []string{"id"}, ResponseRef: "ApprovalRecord"},
	// M5: Teams & Workflows
	{ID: "teams.list", Method: http.MethodGet, Path: "/api/v1/teams", Summary: "List authorized agent teams.", Permission: externalaccess.PermTeamsRead, ResponseRef: "GenericObject"},
	{ID: "teams.upsert", Method: http.MethodPut, Path: "/api/v1/teams", Summary: "Create or update an agent team.", Permission: externalaccess.PermTeamsWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "teams.delete", Method: http.MethodDelete, Path: "/api/v1/teams/{name}", Summary: "Queue desktop approval to delete an agent team.", Permission: externalaccess.PermTeamsWrite, Mutating: true, PathParams: []string{"name"}, ResponseRef: "ApprovalRequired"},
	{ID: "workflows.list", Method: http.MethodGet, Path: "/api/v1/workflows", Summary: "List WARPP workflows.", Permission: externalaccess.PermWorkflowsRead, ResponseRef: "GenericObject"},
	{ID: "workflows.upsert", Method: http.MethodPut, Path: "/api/v1/workflows", Summary: "Create or update a WARPP workflow.", Permission: externalaccess.PermWorkflowsWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "workflows.delete", Method: http.MethodDelete, Path: "/api/v1/workflows/{id}", Summary: "Queue desktop approval to delete a WARPP workflow.", Permission: externalaccess.PermWorkflowsWrite, Mutating: true, PathParams: []string{"id"}, ResponseRef: "ApprovalRequired"},
	{ID: "workflows.run", Method: http.MethodPost, Path: "/api/v1/workflows/{id}/run", Summary: "Run a WARPP workflow under the caller's execution grant.", Permission: externalaccess.PermWorkflowsRun, Mutating: true, PathParams: []string{"id"}, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	// M6: Settings domains, agents CRUD, Pulse, memory/beliefs, project files
	{ID: "settings.logging.get", Method: http.MethodGet, Path: "/api/v1/settings/logging", Summary: "Read live logging settings.", Permission: externalaccess.PermLoggingRead, ResponseRef: "GenericObject"},
	{ID: "settings.logging.update", Method: http.MethodPut, Path: "/api/v1/settings/logging", Summary: "Update live logging settings with optimistic concurrency.", Permission: externalaccess.PermLoggingWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "settings.execution.get", Method: http.MethodGet, Path: "/api/v1/settings/execution", Summary: "Read execution & runtime settings.", Permission: externalaccess.PermExecutionRead, ResponseRef: "GenericObject"},
	{ID: "settings.execution.validate", Method: http.MethodPost, Path: "/api/v1/settings/execution/validate", Summary: "Validate candidate execution settings without saving.", Permission: externalaccess.PermExecutionWrite, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "settings.execution.update", Method: http.MethodPut, Path: "/api/v1/settings/execution", Summary: "Update execution settings (sandbox weakening requires desktop approval).", Permission: externalaccess.PermExecutionWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "settings.prompts.get", Method: http.MethodGet, Path: "/api/v1/settings/prompts", Summary: "Read prompt override settings.", Permission: externalaccess.PermPromptsRead, ResponseRef: "GenericObject"},
	{ID: "settings.prompts.update", Method: http.MethodPut, Path: "/api/v1/settings/prompts", Summary: "Update prompt overrides with optimistic concurrency.", Permission: externalaccess.PermPromptsWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "settings.prompts.preview", Method: http.MethodPost, Path: "/api/v1/settings/prompts/preview", Summary: "Preview rendered system prompt without side effects.", Permission: externalaccess.PermPromptsRead, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "settings.domains.get", Method: http.MethodGet, Path: "/api/v1/settings/domains/{domain}", Summary: "Read a redacted domain settings snapshot (connections, embeddings, browser, speech, memory).", Permission: externalaccess.PermSettingsRead, PathParams: []string{"domain"}, ResponseRef: "GenericObject"},
	{ID: "settings.rollback", Method: http.MethodPost, Path: "/api/v1/settings/rollback", Summary: "Queue desktop approval to roll back desktop settings to the previous revision.", Permission: externalaccess.PermSettingsWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "ApprovalRequired"},
	{ID: "agents.upsert", Method: http.MethodPut, Path: "/api/v1/agents", Summary: "Create or update an agent (enabling computer_use or unsafe flags requires desktop approval).", Permission: externalaccess.PermAgentsWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "agents.delete", Method: http.MethodDelete, Path: "/api/v1/agents/{name}", Summary: "Queue desktop approval to delete an agent.", Permission: externalaccess.PermAgentsWrite, Mutating: true, PathParams: []string{"name"}, ResponseRef: "ApprovalRequired"},
	{ID: "pulse.list", Method: http.MethodGet, Path: "/api/v1/pulse/tasks", Summary: "List Pulse scheduled tasks.", Permission: externalaccess.PermPulseRead, ResponseRef: "GenericObject"},
	{ID: "pulse.upsert", Method: http.MethodPut, Path: "/api/v1/pulse/tasks", Summary: "Create or update a Pulse scheduled task.", Permission: externalaccess.PermPulseWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "pulse.delete", Method: http.MethodDelete, Path: "/api/v1/pulse/tasks/{id}", Summary: "Queue desktop approval to delete a Pulse scheduled task.", Permission: externalaccess.PermPulseWrite, Mutating: true, PathParams: []string{"id"}, ResponseRef: "ApprovalRequired"},
	{ID: "pulse.trigger", Method: http.MethodPost, Path: "/api/v1/pulse/tasks/{id}/trigger", Summary: "Trigger a Pulse scheduled task.", Permission: externalaccess.PermPulseWrite, Mutating: true, PathParams: []string{"id"}, ResponseRef: "GenericObject"},
	{ID: "memory.beliefs.search", Method: http.MethodGet, Path: "/api/v1/memory/beliefs", Summary: "Search beliefs and evolving memory entries.", Permission: externalaccess.PermMemoryRead, ResponseRef: "GenericObject"},
	{ID: "memory.beliefs.upsert", Method: http.MethodPut, Path: "/api/v1/memory/beliefs", Summary: "Create or update a belief entry.", Permission: externalaccess.PermMemoryWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "memory.beliefs.delete", Method: http.MethodDelete, Path: "/api/v1/memory/beliefs/{id}", Summary: "Queue desktop approval to delete a belief entry.", Permission: externalaccess.PermMemoryWrite, Mutating: true, PathParams: []string{"id"}, ResponseRef: "ApprovalRequired"},
	{ID: "files.tree", Method: http.MethodGet, Path: "/api/v1/projects/{id}/tree", Summary: "List files in an authorized project.", Permission: externalaccess.PermFilesRead, PathParams: []string{"id"}, ResponseRef: "GenericObject"},
	{ID: "files.read", Method: http.MethodGet, Path: "/api/v1/projects/{id}/file", Summary: "Read a bounded UTF-8 file from an authorized project with SHA-256 hash.", Permission: externalaccess.PermFilesRead, PathParams: []string{"id"}, ResponseRef: "GenericObject"},
	{ID: "files.undo", Method: http.MethodPost, Path: "/api/v1/projects/{id}/undo", Summary: "Atomically restore a project file guarded by expected SHA-256.", Permission: externalaccess.PermFilesWrite, Mutating: true, PathParams: []string{"id"}, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "projects.mount", Method: http.MethodPost, Path: "/api/v1/projects/mount-requests", Summary: "Queue desktop approval to mount a local folder as a Manifold project.", Permission: externalaccess.PermProjectsMount, Mutating: true, RequestRef: "GenericObject", ResponseRef: "ApprovalRequired"},
	// M7: Secrets, MCP servers, decisions, observability, computer-use read-only, relaunch
	{ID: "secrets.list", Method: http.MethodGet, Path: "/api/v1/secrets", Summary: "List named secret metadata (values are never returned).", Permission: externalaccess.PermSecretsReadMeta, ResponseRef: "GenericObject"},
	{ID: "secrets.upsert", Method: http.MethodPut, Path: "/api/v1/secrets", Summary: "Queue desktop approval to create or rotate a named secret.", Permission: externalaccess.PermSecretsWrite, Mutating: true, RequestRef: "GenericObject", ResponseRef: "ApprovalRequired"},
	{ID: "secrets.delete", Method: http.MethodDelete, Path: "/api/v1/secrets/{name}", Summary: "Queue desktop approval to delete a named secret.", Permission: externalaccess.PermSecretsWrite, Mutating: true, PathParams: []string{"name"}, ResponseRef: "ApprovalRequired"},
	{ID: "secrets.bind", Method: http.MethodPost, Path: "/api/v1/secrets/bindings", Summary: "Queue desktop approval to bind a named secret to an explicit outbound origin.", Permission: externalaccess.PermSecretsBind, Mutating: true, RequestRef: "GenericObject", ResponseRef: "ApprovalRequired"},
	{ID: "mcp.servers.list", Method: http.MethodGet, Path: "/api/v1/mcp/servers", Summary: "List redacted MCP server configurations.", Permission: externalaccess.PermMCPRead, ResponseRef: "GenericObject"},
	{ID: "mcp.servers.validate", Method: http.MethodPost, Path: "/api/v1/mcp/servers/validate-schema", Summary: "Validate an MCP server configuration and check anti-self-recursion rules without launching anything.", Permission: externalaccess.PermMCPManage, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "mcp.servers.upsert", Method: http.MethodPut, Path: "/api/v1/mcp/servers", Summary: "Queue desktop approval to create or update an MCP server configuration.", Permission: externalaccess.PermMCPManage, Mutating: true, RequestRef: "GenericObject", ResponseRef: "ApprovalRequired"},
	{ID: "mcp.servers.delete", Method: http.MethodDelete, Path: "/api/v1/mcp/servers/{name}", Summary: "Queue desktop approval to delete an MCP server configuration.", Permission: externalaccess.PermMCPManage, Mutating: true, PathParams: []string{"name"}, ResponseRef: "ApprovalRequired"},
	{ID: "decisions.defaults", Method: http.MethodGet, Path: "/api/v1/decisions/defaults", Summary: "Read default Decision Engine endpoint metadata.", Permission: externalaccess.PermDecisionsRead, ResponseRef: "GenericObject"},
	{ID: "decisions.run", Method: http.MethodPost, Path: "/api/v1/decisions/run", Summary: "Execute a Decision Engine call (outbound secrets require approved destination bindings).", Permission: externalaccess.PermDecisionsRun, Mutating: true, RequestRef: "GenericObject", ResponseRef: "GenericObject"},
	{ID: "observability.snapshot", Method: http.MethodGet, Path: "/api/v1/observability/snapshot", Summary: "Read redacted observability summary counters.", Permission: externalaccess.PermObservabilityRead, ResponseRef: "GenericObject"},
	{ID: "computer_use.get", Method: http.MethodGet, Path: "/api/v1/settings/computer-use", Summary: "Read Computer Use state (strictly read-only externally).", Permission: externalaccess.PermComputerUseRead, ResponseRef: "GenericObject"},
	{ID: "relaunch.request", Method: http.MethodPost, Path: "/api/v1/admin/relaunch", Summary: "Queue desktop approval to relaunch Manifold Desktop.", Permission: externalaccess.PermRelaunchRequest, Mutating: true, ResponseRef: "ApprovalRequired"},
}

// BuildOpenAPIDocument generates the OpenAPI 3.1.1 specification for the external REST API.
func BuildOpenAPIDocument(serverURL string) map[string]any {
	paths := make(map[string]map[string]any)
	for _, op := range v1Operations {
		item, ok := paths[op.Path]
		if !ok {
			item = make(map[string]any)
			paths[op.Path] = item
		}
		entry := map[string]any{
			"operationId": op.ID,
			"summary":     op.Summary,
			"security":    []map[string][]string{{"bearerAuth": {}}},
			"responses": map[string]any{
				"200": map[string]any{
					"description": "Success",
					"content": map[string]any{
						"application/json": map[string]any{
							"schema": map[string]any{"$ref": "#/components/schemas/" + op.ResponseRef},
						},
					},
				},
				"401": map[string]any{"description": "Unauthenticated"},
				"403": map[string]any{"description": "Permission denied"},
			},
		}
		if op.Permission != "" {
			entry["x-manifold-permission"] = string(op.Permission)
		}
		if len(op.PathParams) > 0 {
			params := make([]map[string]any, 0, len(op.PathParams))
			for _, name := range op.PathParams {
				params = append(params, map[string]any{
					"name":     name,
					"in":       "path",
					"required": true,
					"schema":   map[string]any{"type": "string"},
				})
			}
			entry["parameters"] = params
		}
		if op.RequestRef != "" {
			entry["requestBody"] = map[string]any{
				"required": true,
				"content": map[string]any{
					"application/json": map[string]any{
						"schema": map[string]any{"$ref": "#/components/schemas/" + op.RequestRef},
					},
				},
			}
		}
		methodKey := lowerMethod(op.Method)
		item[methodKey] = entry
	}

	return map[string]any{
		"openapi": "3.1.1",
		"info": map[string]any{
			"title":   "Manifold External Control API",
			"version": "1.0.0",
		},
		"servers": []map[string]any{{"url": serverURL}},
		"paths":   paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":   "http",
					"scheme": "bearer",
				},
			},
			"schemas": openAPISchemas(),
		},
	}
}

func openAPISchemas() map[string]any {
	return map[string]any{
		"Status": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status":               map[string]any{"type": "string"},
				"version":              map[string]any{"type": "string"},
				"ready":                map[string]any{"type": "boolean"},
				"active_db_generation": map[string]any{"type": "string"},
			},
			"required":             []string{"status", "version", "ready", "active_db_generation"},
			"additionalProperties": false,
		},
		"Capabilities": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"principal_id":   map[string]any{"type": "string"},
				"label":          map[string]any{"type": "string"},
				"preset":         map[string]any{"type": "string"},
				"grant_revision": map[string]any{"type": "integer"},
				"permissions":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
			"additionalProperties": false,
		},
		"AgentSummary": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":            map[string]any{"type": "string"},
				"description":     map[string]any{"type": "string"},
				"provider":        map[string]any{"type": "string"},
				"model":           map[string]any{"type": "string"},
				"paused":          map[string]any{"type": "boolean"},
				"enable_tools":    map[string]any{"type": "boolean"},
				"desktop_control": map[string]any{"type": "boolean"},
			},
			"additionalProperties": false,
		},
		"AgentList": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agents": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/AgentSummary"}},
			},
			"required":             []string{"agents"},
			"additionalProperties": false,
		},
		"AgentDetail": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":            map[string]any{"type": "string"},
				"description":     map[string]any{"type": "string"},
				"provider":        map[string]any{"type": "string"},
				"model":           map[string]any{"type": "string"},
				"paused":          map[string]any{"type": "boolean"},
				"enable_tools":    map[string]any{"type": "boolean"},
				"allow_tools":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"desktop_control": map[string]any{"type": "boolean"},
			},
			"additionalProperties": false,
		},
		"ProjectSummary": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":         map[string]any{"type": "string"},
				"name":       map[string]any{"type": "string"},
				"mounted":    map[string]any{"type": "boolean"},
				"updated_at": map[string]any{"type": "string", "format": "date-time"},
			},
			"required":             []string{"id", "name", "mounted", "updated_at"},
			"additionalProperties": false,
		},
		"ProjectList": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"projects": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/ProjectSummary"}},
			},
			"required":             []string{"projects"},
			"additionalProperties": false,
		},
		"PriceRule": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"provider": map[string]any{"type": "string", "enum": []string{"openai", "anthropic", "google"}},
				"model":    map[string]any{"type": "string"},
				"from":     map[string]any{"type": "string", "format": "date"},
				"currency": map[string]any{"type": "string"},
				"input":    map[string]any{"type": "number"},
				"output":   map[string]any{"type": "number"},
				"cached":   map[string]any{"type": "number"},
			},
			"required":             []string{"provider", "model", "from", "currency", "input", "output"},
			"additionalProperties": false,
		},
		"PricingState": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"domain":           map[string]any{"type": "string"},
				"revision":         map[string]any{"type": "integer"},
				"active":           map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/PriceRule"}},
				"saved":            map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/PriceRule"}},
				"restart_required": map[string]any{"type": "boolean"},
				"restart_fields":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"commit_status":    map[string]any{"type": "string"},
			},
			"required":             []string{"domain", "revision", "active", "saved", "restart_required", "commit_status"},
			"additionalProperties": false,
		},
		"PricingValidationInput": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"rules": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/PriceRule"}},
			},
			"required":             []string{"rules"},
			"additionalProperties": false,
		},
		"PricingValidationResult": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"valid":      map[string]any{"type": "boolean"},
				"rule_count": map[string]any{"type": "integer"},
				"error":      map[string]any{"type": "string"},
			},
			"required":             []string{"valid", "rule_count"},
			"additionalProperties": false,
		},
		"PricingUpdateInput": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"expected_revision": map[string]any{"type": "integer"},
				"rules":             map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/PriceRule"}},
				"idempotency_key":   map[string]any{"type": "string"},
			},
			"required":             []string{"expected_revision", "rules", "idempotency_key"},
			"additionalProperties": false,
		},
		"ApprovalRequired": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status":             map[string]any{"type": "string"},
				"approval_id":        map[string]any{"type": "string"},
				"expires_in_seconds": map[string]any{"type": "integer"},
				"operation":          map[string]any{"type": "string"},
				"summary":            map[string]any{"type": "string"},
			},
			"required":             []string{"status", "approval_id", "expires_in_seconds", "operation", "summary"},
			"additionalProperties": false,
		},
		"ApprovalRecord": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"approval_id":   map[string]any{"type": "string"},
				"operation":     map[string]any{"type": "string"},
				"resource_type": map[string]any{"type": "string"},
				"resource_id":   map[string]any{"type": "string"},
				"summary":       map[string]any{"type": "string"},
				"status":        map[string]any{"type": "string"},
				"error_message": map[string]any{"type": "string"},
				"created_at":    map[string]any{"type": "string", "format": "date-time"},
				"expires_at":    map[string]any{"type": "string", "format": "date-time"},
			},
			"additionalProperties": true,
		},
		"GenericObject": map[string]any{
			"type":                 "object",
			"additionalProperties": true,
		},
	}
}

func lowerMethod(method string) string {
	switch method {
	case http.MethodGet:
		return "get"
	case http.MethodPost:
		return "post"
	case http.MethodPut:
		return "put"
	case http.MethodPatch:
		return "patch"
	case http.MethodDelete:
		return "delete"
	default:
		return method
	}
}

func marshalOpenAPI(serverURL string) ([]byte, error) {
	return json.MarshalIndent(BuildOpenAPIDocument(serverURL), "", "  ")
}
