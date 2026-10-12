package apidocs

import (
	"net/http"
	"sort"
)

func routeCatalog() []routeSpec {
	routes := make([]routeSpec, 0)
	routes = append(routes, routeCatalogPart1()...)
	routes = append(routes, routeCatalogPart2()...)
	routes = append(routes, routeCatalogPart3()...)
	routes = append(routes, routeCatalogPart4()...)
	routes = append(routes, routeCatalogPart5()...)
	routes = append(routes, routeCatalogPart6()...)
	routes = append(routes, routeCatalogPart7()...)
	routes = append(routes, routeCatalogPart8()...)
	routes = append(routes, routeCatalogPart9()...)
	routes = append(routes, routeCatalogPart10()...)
	routes = append(routes, routeCatalogPart11()...)
	routes = append(routes, routeCatalogPart12()...)

	// Keep deterministic ordering if this list is ever appended conditionally.
	sort.SliceStable(routes, func(i, j int) bool {
		return routes[i].path < routes[j].path
	})
	return routes
}

func routeCatalogPart1() []routeSpec {
	return []routeSpec{
		{path: "/healthz", operations: []operationSpec{
			jsonOp(http.MethodGet, "System", "Health check", false, withDescription("Simple liveness probe.")),
		}},
		{path: "/readyz", operations: []operationSpec{
			jsonOp(http.MethodGet, "System", "Readiness check", false, withDescription("Simple readiness probe.")),
		}},
		{path: "/openapi.json", operations: []operationSpec{
			jsonOp(http.MethodGet, "Docs", "OpenAPI spec", false, withDescription("OpenAPI JSON document for this server."), withSuccess(http.StatusOK)),
		}},
		{path: "/api/openapi.json", operations: []operationSpec{
			jsonOp(http.MethodGet, "Docs", "OpenAPI spec (API alias)", false, withDescription("Alias of /openapi.json."), withSuccess(http.StatusOK)),
		}},
		{path: "/api-docs", operations: []operationSpec{
			jsonOp(http.MethodGet, "Docs", "Interactive API docs", false, withDescription("Swagger UI page."), withResponseMode("html"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/docs", operations: []operationSpec{
			jsonOp(http.MethodGet, "Docs", "Interactive API docs (API alias)", false, withDescription("Alias of /api-docs."), withResponseMode("html"), withSuccess(http.StatusOK)),
		}},
		{path: "/auth/login", operations: []operationSpec{
			jsonOp(http.MethodGet, "Auth", "Start login flow", false, withDescription("Initiates OIDC/OAuth2 login when auth is configured."), withSuccess(http.StatusFound), withResponseMode("none")),
		}},
		{path: "/auth/callback", operations: []operationSpec{
			jsonOp(http.MethodGet, "Auth", "Auth callback", false, withDescription("OIDC/OAuth2 callback endpoint."), withSuccess(http.StatusFound), withResponseMode("none")),
			jsonOp(http.MethodPost, "Auth", "Auth callback (form_post)", false, withDescription("OIDC callback endpoint for providers that require response_mode=form_post, such as Apple."), withRequestBody("form"), withSuccess(http.StatusFound), withResponseMode("none")),
		}},
	}
}

func routeCatalogPart2() []routeSpec {
	return []routeSpec{
		{path: "/api/decisions/defaults", operations: []operationSpec{
			jsonOp(http.MethodGet, "Decisions", "Decision endpoint presets", true),
		}},
		{path: "/api/decisions/run", operations: []operationSpec{
			jsonOp(http.MethodPost, "Decisions", "Run a decision request", true, withRequestBody("json"), withDescription("Send protocol, endpoint, optional apiKeySecret, and the exact provider payload. Returns upstream status, elapsedMs, and body; provider errors retain their upstream status in this envelope.")),
		}},
		{path: "/auth/logout", operations: []operationSpec{
			jsonOp(http.MethodGet, "Auth", "Logout", false, withDescription("Ends local session and may redirect to upstream IdP logout."), withSuccess(http.StatusFound), withResponseMode("none")),
		}},
		{path: "/api/me", operations: []operationSpec{
			jsonOp(http.MethodGet, "Auth", "Current user profile", true),
		}},
		{path: "/api/users", operations: []operationSpec{
			jsonOp(http.MethodGet, "Auth", "List users", true),
			jsonOp(http.MethodPost, "Auth", "Create user", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/users/{id}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Auth", "Get user", true),
			jsonOp(http.MethodPut, "Auth", "Update user", true, withRequestBody("json")),
			jsonOp(http.MethodDelete, "Auth", "Delete user", true, withResponseMode("none")),
		}},
		{path: "/api/status", operations: []operationSpec{
			jsonOp(http.MethodGet, "System", "Specialist status", true),
		}},
		{path: "/api/runs", operations: []operationSpec{
			jsonOp(http.MethodGet, "Metrics", "List recent runs", true),
		}},
		{path: "/api/runs/{run_id}/timeline", operations: []operationSpec{
			jsonOp(http.MethodGet, "Metrics", "Replayable timeline for a run", true),
		}},
		{path: "/api/fleet/state", operations: []operationSpec{
			jsonOp(http.MethodGet, "Fleet", "Get current fleet snapshot", true),
		}},
	}
}

func routeCatalogPart3() []routeSpec {
	return []routeSpec{
		{path: "/api/fleet/events", operations: []operationSpec{
			jsonOp(http.MethodGet, "Fleet", "Subscribe to fleet events", true, withResponseMode("sse")),
		}},
		{path: "/api/trust/budgets", operations: []operationSpec{
			jsonOp(http.MethodGet, "Trust", "List trust budgets", true),
		}},
		{path: "/api/trust/budgets/{name}/spend", operations: []operationSpec{
			jsonOp(http.MethodPost, "Trust", "Spend trust budget", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/trust/budgets/{name}/refill", operations: []operationSpec{
			jsonOp(http.MethodPost, "Trust", "Refill trust budget", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/constitution/versions", operations: []operationSpec{
			jsonOp(http.MethodGet, "Constitution", "List constitution versions", true),
			jsonOp(http.MethodPost, "Constitution", "Create constitution version", true, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/constitution/versions/{id}/activate", operations: []operationSpec{
			jsonOp(http.MethodPost, "Constitution", "Activate constitution version", true, withSuccess(http.StatusOK)),
		}},
		{path: "/api/metrics/tokens", operations: []operationSpec{
			jsonOp(http.MethodGet, "Metrics", "Token usage metrics", true, withQuery(
				qp("window", "string", "Lookback duration (e.g. 1h, 24h, 7d).", false),
				qp("windowSeconds", "integer", "Lookback window in seconds.", false),
			)),
		}},
		{path: "/api/metrics/memory", operations: []operationSpec{
			jsonOp(http.MethodGet, "Metrics", "Evolving memory metrics", true, withQuery(
				qp("window", "string", "Lookback duration (e.g. 1h, 24h, 7d).", false),
				qp("windowSeconds", "integer", "Lookback window in seconds.", false),
			)),
		}},
	}
}

func routeCatalogPart4() []routeSpec {
	return []routeSpec{
		{path: "/api/metrics/traces", operations: []operationSpec{
			jsonOp(http.MethodGet, "Metrics", "Trace metrics", true, withQuery(
				qp("window", "string", "Lookback duration.", false),
				qp("windowSeconds", "integer", "Lookback in seconds.", false),
				qp("limit", "integer", "Maximum number of traces.", false),
			)),
		}},
		{path: "/api/metrics/logs", operations: []operationSpec{
			jsonOp(http.MethodGet, "Metrics", "Log metrics", true, withQuery(
				qp("window", "string", "Lookback duration.", false),
				qp("windowSeconds", "integer", "Lookback in seconds.", false),
				qp("limit", "integer", "Maximum number of logs.", false),
			)),
		}},
		{path: "/api/config/agentd", operations: []operationSpec{
			jsonOp(http.MethodGet, "System", "Get runtime config", true),
			jsonOp(http.MethodPost, "System", "Update runtime config", true, withRequestBody("json"), withSuccess(http.StatusOK)),
			jsonOp(http.MethodPut, "System", "Replace runtime config", true, withRequestBody("json"), withSuccess(http.StatusOK)),
			jsonOp(http.MethodPatch, "System", "Patch runtime config", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/agent/run", operations: []operationSpec{
			jsonOp(http.MethodPost, "Chat", "Run orchestrator agent", true, withRequestBody("json"), withSuccess(http.StatusOK), withResponseMode("sse"), withQuery(
				qp("specialist", "string", "Force a specific specialist.", false),
				qp("team", "string", "Route the run through a team orchestrator.", false),
				qp("group", "string", "Legacy alias of team.", false),
			)),
		}},
		{path: "/agent/vision", operations: []operationSpec{
			jsonOp(http.MethodPost, "Media", "Run vision prompt with uploaded images", true, withRequestBody("multipart"), withSuccess(http.StatusOK), withResponseMode("sse")),
		}},
		{path: "/api/prompt", operations: []operationSpec{
			jsonOp(http.MethodPost, "Chat", "Run prompt endpoint", true, withRequestBody("json"), withSuccess(http.StatusOK), withResponseMode("sse")),
		}},
		{path: "/audio/{filename}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Media", "Fetch generated audio file", false, withResponseMode("binary"), withSuccess(http.StatusOK)),
		}},
		{path: "/stt", operations: []operationSpec{
			jsonOp(http.MethodPost, "Media", "Speech-to-text transcription", true, withRequestBody("multipart"), withSuccess(http.StatusOK)),
		}},
	}
}

func routeCatalogPart5() []routeSpec {
	return []routeSpec{
		{path: "/api/me/preferences", operations: []operationSpec{
			jsonOp(http.MethodGet, "Projects", "Get user preferences", true),
			jsonOp(http.MethodPut, "Projects", "Update user preferences", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/me/preferences/project", operations: []operationSpec{
			jsonOp(http.MethodPost, "Projects", "Set active project", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/projects", operations: []operationSpec{
			jsonOp(http.MethodGet, "Projects", "List projects", true),
			jsonOp(http.MethodPost, "Projects", "Create project", true, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/projects/{project_id}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Projects", "Get project root listing", true),
			jsonOp(http.MethodDelete, "Projects", "Delete project", true, withResponseMode("none"), withSuccess(http.StatusNoContent)),
		}},
		{path: "/api/projects/{project_id}/archive", operations: []operationSpec{
			jsonOp(http.MethodGet, "Projects", "Download project archive (.tar.gz)", true, withResponseMode("binary"), withQuery(
				qp("path", "string", "Optional project subpath (directory or file) to archive.", false),
			)),
		}},
		{path: "/api/projects/{project_id}/tree", operations: []operationSpec{
			jsonOp(http.MethodGet, "Projects", "List project tree entries", true, withQuery(
				qp("path", "string", "Directory path to list (default root).", false),
			)),
		}},
		{path: "/api/projects/{project_id}/files", operations: []operationSpec{
			jsonOp(http.MethodGet, "Projects", "Read file", true, withResponseMode("binary"), withQuery(
				qp("path", "string", "File path within the project.", true),
			)),
			jsonOp(http.MethodPost, "Projects", "Upload/create file", true, withRequestBody("multipart"), withSuccess(http.StatusCreated), withQuery(
				qp("path", "string", "Target directory path.", false),
				qp("name", "string", "File name.", false),
			)),
			jsonOp(http.MethodDelete, "Projects", "Delete file", true, withResponseMode("none"), withSuccess(http.StatusNoContent), withQuery(
				qp("path", "string", "File path to remove.", true),
			)),
		}},
		{path: "/api/projects/{project_id}/dirs", operations: []operationSpec{
			jsonOp(http.MethodPost, "Projects", "Create directory", true, withSuccess(http.StatusCreated), withResponseMode("none"), withQuery(
				qp("path", "string", "Directory path to create.", true),
			)),
		}},
	}
}

func routeCatalogPart6() []routeSpec {
	return []routeSpec{
		{path: "/api/projects/{project_id}/move", operations: []operationSpec{
			jsonOp(http.MethodPost, "Projects", "Move/rename path", true, withRequestBody("json"), withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/chat/sessions", operations: []operationSpec{
			jsonOp(http.MethodGet, "Chat", "List chat sessions", true),
			jsonOp(http.MethodPost, "Chat", "Create chat session", true, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/chat/sessions/{session_id}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Chat", "Get chat session", true),
			jsonOp(http.MethodPatch, "Chat", "Update chat session", true, withRequestBody("json"), withSuccess(http.StatusOK)),
			jsonOp(http.MethodDelete, "Chat", "Delete chat session", true, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/chat/sessions/{session_id}/messages", operations: []operationSpec{
			jsonOp(http.MethodGet, "Chat", "List chat messages", true, withQuery(
				qp("limit", "integer", "Optional message limit.", false),
			)),
			jsonOp(http.MethodDelete, "Chat", "Delete messages after marker", true, withResponseMode("none"), withSuccess(http.StatusNoContent), withQuery(
				qp("after", "string", "Delete messages after this message ID.", true),
				qp("inclusive", "boolean", "Include the marker message in delete.", false),
			)),
		}},
		{path: "/api/chat/sessions/{session_id}/messages/{message_id}", operations: []operationSpec{
			jsonOp(http.MethodDelete, "Chat", "Delete one chat message", true, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/chat/sessions/{session_id}/title", operations: []operationSpec{
			jsonOp(http.MethodPost, "Chat", "Generate/apply session title", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/specialists/defaults", operations: []operationSpec{
			jsonOp(http.MethodGet, "Specialists", "Get provider defaults", true),
		}},
		{path: "/api/specialists", operations: []operationSpec{
			jsonOp(http.MethodGet, "Specialists", "List specialists", true),
			jsonOp(http.MethodPost, "Specialists", "Create specialist", true, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
	}
}

func routeCatalogPart7() []routeSpec {
	return []routeSpec{
		{path: "/api/specialists/{name}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Specialists", "Get specialist", true),
			jsonOp(http.MethodPut, "Specialists", "Update specialist", true, withRequestBody("json"), withSuccess(http.StatusOK)),
			jsonOp(http.MethodDelete, "Specialists", "Delete specialist", true, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/teams", operations: []operationSpec{
			jsonOp(http.MethodGet, "Teams", "List teams", true),
			jsonOp(http.MethodPost, "Teams", "Create team", true, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/teams/{name}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Teams", "Get team", true),
			jsonOp(http.MethodPut, "Teams", "Update team", true, withRequestBody("json"), withSuccess(http.StatusOK)),
			jsonOp(http.MethodDelete, "Teams", "Delete team", true, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/teams/{name}/members/{specialist}", operations: []operationSpec{
			jsonOp(http.MethodPut, "Teams", "Add specialist to team", true, withSuccess(http.StatusNoContent), withResponseMode("none")),
			jsonOp(http.MethodDelete, "Teams", "Remove specialist from team", true, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/warpp/catalog", operations: []operationSpec{
			jsonOp(http.MethodGet, "Warpp", "List node manifests and coercions", true),
		}},
		{path: "/api/warpp/workflows", operations: []operationSpec{
			jsonOp(http.MethodGet, "Warpp", "List WARPP workflows", true),
		}},
		{path: "/api/warpp/workflows/{workflow_id}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Warpp", "Get WARPP workflow", true),
			jsonOp(http.MethodPut, "Warpp", "Create/update WARPP workflow", true, withRequestBody("json"), withSuccess(http.StatusOK)),
			jsonOp(http.MethodDelete, "Warpp", "Delete WARPP workflow", true, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/warpp/validate", operations: []operationSpec{
			jsonOp(http.MethodPost, "Warpp", "Validate WARPP workflow", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/studio/status", operations: []operationSpec{
			jsonOp(http.MethodGet, "Studio", "Get Studio capabilities", true,
				withDescription("Reports whether Studio is usable, available export formats, ffmpeg availability, upload limits and the resolved host GPU adapter.")),
		}},
		{path: "/api/studio/projects", operations: []operationSpec{
			jsonOp(http.MethodGet, "Studio", "List Studio projects", true),
			jsonOp(http.MethodPost, "Studio", "Create Studio project", true, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/studio/projects/{project_id}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Studio", "Get Studio project", true),
			jsonOp(http.MethodPut, "Studio", "Replace Studio project document", true,
				withRequestBody("json"), withSuccess(http.StatusOK),
				withDescription("Optimistic concurrency: supply base_version in the body or If-Match. Returns 409 when the stored version has moved on, meaning refetch and replay.")),
			jsonOp(http.MethodDelete, "Studio", "Delete Studio project", true, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/studio/projects/{project_id}/assets", operations: []operationSpec{
			jsonOp(http.MethodGet, "Studio", "List song assets", true),
			jsonOp(http.MethodPost, "Studio", "Upload a song asset", true,
				withRequestBody("json"), withSuccess(http.StatusCreated),
				withDescription("Accepts either multipart/form-data with a `file` part, or JSON {name, data} where data is standard base64. The JSON form exists because the packaged desktop webview forwards only a request's HTTPBody to its custom-scheme handler, so a binary body arrives empty. Both paths converge on one store call: content is identified by its own bytes rather than by the declared name or type, capped, and addressed by SHA-256, so re-uploading identical content returns the existing asset with deduplicated=true. 415 means the bytes are not a format Studio stores; 413 means the file exceeds studio.assets.maxBytes.")),
		}},
		{path: "/api/studio/projects/{project_id}/assets/{asset_id}", operations: []operationSpec{
			jsonOp(http.MethodDelete, "Studio", "Delete a song asset", true,
				withSuccess(http.StatusNoContent), withResponseMode("none"),
				withDescription("Removes the asset row, and its file once no other asset in the song references the same content.")),
		}},
		{path: "/api/studio/projects/{project_id}/assets/{asset_id}/content", operations: []operationSpec{
			jsonOp(http.MethodGet, "Studio", "Download a song asset", true,
				withResponseMode("none"),
				withDescription("Streams the stored bytes with Range support, which is what lets a waveform view fetch only the span it is about to draw. Content-addressed bytes never change, so the response is cacheable indefinitely and the content hash is the ETag.")),
		}},
		{path: "/api/studio/projects/{project_id}/events", operations: []operationSpec{
			jsonOp(http.MethodGet, "Studio", "Stream Studio document events", true,
				withResponseMode("sse"),
				withDescription("Server-sent events for one song. The stream opens with a snapshot carrying the current version, then delivers op_applied events as they are written, each echoing the writer's origin so a client can skip its own edit. There is no replay: a client that misses events, or that falls behind far enough to be disconnected, recovers by refetching the document.")),
		}},
		{path: "/api/studio/projects/{project_id}/ops", operations: []operationSpec{
			jsonOp(http.MethodPost, "Studio", "Apply an operation batch", true,
				withRequestBody("json"), withSuccess(http.StatusOK),
				withDescription("The incremental editor write path. The body carries base_version, the operation batch and an optional origin. Batches are atomic and validated: 409 means the stored version moved on (refetch and replay), 422 means the edit was well-formed but inapplicable to this document. The response returns the new version and the inverse batch, which the caller pushes onto its undo stack.")),
		}},
	}
}

func routeCatalogPart8() []routeSpec {
	return []routeSpec{
		{path: "/api/warpp/runs", operations: []operationSpec{
			jsonOp(http.MethodPost, "Warpp", "Start WARPP run", true, withRequestBody("json"), withSuccess(http.StatusAccepted)),
		}},
		{path: "/api/warpp/runs/{run_id}/events", operations: []operationSpec{
			jsonOp(http.MethodGet, "Warpp", "Get or stream WARPP run events", true, withSuccess(http.StatusOK), withResponseMode("sse")),
		}},
		{path: "/api/durable/tasks", operations: []operationSpec{
			jsonOp(http.MethodGet, "Durable", "List durable tasks", true),
			jsonOp(http.MethodPost, "Durable", "Spawn durable task", true, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/durable/tasks/{task_id}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Durable", "Get durable task state", true),
		}},
		{path: "/api/durable/tasks/{task_id}/events", operations: []operationSpec{
			jsonOp(http.MethodGet, "Durable", "Get or stream durable task events", true, withSuccess(http.StatusOK), withResponseMode("sse")),
		}},
		{path: "/api/durable/tasks/{task_id}/cancel", operations: []operationSpec{
			jsonOp(http.MethodPost, "Durable", "Cancel durable task", true, withSuccess(http.StatusOK)),
		}},
		{path: "/api/durable/tasks/{task_id}/retry", operations: []operationSpec{
			jsonOp(http.MethodPost, "Durable", "Retry durable task", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/durable/events", operations: []operationSpec{
			jsonOp(http.MethodPost, "Durable", "Emit durable event", true, withRequestBody("json"), withSuccess(http.StatusAccepted)),
		}},
	}
}

func routeCatalogPart9() []routeSpec {
	return []routeSpec{

		{path: "/api/mcp/servers", operations: []operationSpec{
			jsonOp(http.MethodGet, "MCP", "List MCP servers", true),
			jsonOp(http.MethodPost, "MCP", "Create MCP server", true, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/mcp/servers/{name}", operations: []operationSpec{
			jsonOp(http.MethodPut, "MCP", "Update MCP server", true, withRequestBody("json"), withSuccess(http.StatusOK)),
			jsonOp(http.MethodDelete, "MCP", "Delete MCP server", true, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/mcp/oauth/start", operations: []operationSpec{
			jsonOp(http.MethodPost, "MCP", "Start MCP OAuth flow", true, withRequestBody("json"), withSuccess(http.StatusOK)),
		}},
		{path: "/api/mcp/oauth/callback", operations: []operationSpec{
			jsonOp(http.MethodGet, "MCP", "MCP OAuth callback", false, withResponseMode("html"), withSuccess(http.StatusOK)),
		}},
		{path: "/debug/memory", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Memory debug root", true),
		}},
		{path: "/debug/memory/sessions", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "List debug memory sessions", true),
		}},
		{path: "/debug/memory/sessions/{session_id}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Get debug memory session detail", true),
		}},
	}
}

func routeCatalogPart10() []routeSpec {
	return []routeSpec{
		{path: "/debug/memory/entries", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "List debug memory entries", true, withQuery(
				qp("session_id", "string", "Session ID to inspect.", true),
				qp("limit", "integer", "Optional entry limit.", false),
			)),
		}},
		{path: "/debug/memory/plan", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Get derived memory plan", true, withQuery(
				qp("session_id", "string", "Session ID to inspect.", true),
			)),
		}},
		{path: "/debug/memory/evolving", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Get evolving memory debug info", true),
		}},
		{path: "/debug/memory/explain", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Explain evolving memory search scoring", true, withQuery(
				qp("query", "string", "Memory search query to explain.", true),
				qp("session", "string", "Session ID to inspect.", false),
				qp("user", "integer", "User ID when auth is disabled.", false),
			)),
		}},
		{path: "/api/debug/memory", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Memory debug root (API alias)", true),
		}},
		{path: "/api/debug/memory/sessions", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "List debug memory sessions (API alias)", true),
		}},
		{path: "/api/debug/memory/sessions/{session_id}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Get debug memory session detail (API alias)", true),
		}},
		{path: "/api/debug/memory/entries", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "List debug memory entries (API alias)", true, withQuery(
				qp("session_id", "string", "Session ID to inspect.", true),
				qp("limit", "integer", "Optional entry limit.", false),
			)),
		}},
	}
}

func routeCatalogPart11() []routeSpec {
	return []routeSpec{
		{path: "/api/debug/memory/plan", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Get derived memory plan (API alias)", true, withQuery(
				qp("session_id", "string", "Session ID to inspect.", true),
			)),
		}},
		{path: "/api/debug/memory/evolving", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Get evolving memory debug info (API alias)", true),
		}},
		{path: "/api/debug/memory/explain", operations: []operationSpec{
			jsonOp(http.MethodGet, "Debug", "Explain evolving memory search scoring (API alias)", true, withQuery(
				qp("query", "string", "Memory search query to explain.", true),
				qp("session", "string", "Session ID to inspect.", false),
				qp("user", "integer", "User ID when auth is disabled.", false),
			)),
		}},
		{path: "/api/v1/playground/prompts", operations: []operationSpec{
			jsonOp(http.MethodGet, "Playground", "List prompts", false, withQuery(
				qp("q", "string", "Prompt search query.", false),
				qp("tag", "string", "Filter by tag.", false),
				qp("page", "integer", "Page number.", false),
				qp("per_page", "integer", "Page size.", false),
			)),
			jsonOp(http.MethodPost, "Playground", "Create prompt", false, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/v1/playground/prompts/{promptID}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Playground", "Get prompt", false),
			jsonOp(http.MethodDelete, "Playground", "Delete prompt", false, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/v1/playground/prompts/{promptID}/versions", operations: []operationSpec{
			jsonOp(http.MethodGet, "Playground", "List prompt versions", false),
			jsonOp(http.MethodPost, "Playground", "Create prompt version", false, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/v1/playground/datasets", operations: []operationSpec{
			jsonOp(http.MethodGet, "Playground", "List datasets", false),
			jsonOp(http.MethodPost, "Playground", "Create dataset", false, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/v1/playground/datasets/{datasetID}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Playground", "Get dataset", false),
			jsonOp(http.MethodPut, "Playground", "Update dataset", false, withRequestBody("json"), withSuccess(http.StatusOK)),
			jsonOp(http.MethodDelete, "Playground", "Delete dataset", false, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
	}
}

func routeCatalogPart12() []routeSpec {
	return []routeSpec{
		{path: "/api/v1/playground/experiments", operations: []operationSpec{
			jsonOp(http.MethodGet, "Playground", "List experiments", false),
			jsonOp(http.MethodPost, "Playground", "Create experiment; include optional execution.specialistName to run tasks through a specialist with tools", false, withRequestBody("json"), withSuccess(http.StatusCreated)),
		}},
		{path: "/api/v1/playground/experiments/{experimentID}", operations: []operationSpec{
			jsonOp(http.MethodGet, "Playground", "Get experiment", false),
			jsonOp(http.MethodDelete, "Playground", "Delete experiment", false, withSuccess(http.StatusNoContent), withResponseMode("none")),
		}},
		{path: "/api/v1/playground/experiments/{experimentID}/runs", operations: []operationSpec{
			jsonOp(http.MethodGet, "Playground", "List experiment runs", false),
			jsonOp(http.MethodPost, "Playground", "Start experiment run using the experiment's direct LLM or specialist execution settings", false, withSuccess(http.StatusAccepted)),
		}},
		{path: "/api/v1/playground/runs/{runID}/results", operations: []operationSpec{
			jsonOp(http.MethodGet, "Playground", "List run results", false),
		}},
	}
}
