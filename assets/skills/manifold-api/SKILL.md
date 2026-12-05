---
name: manifold-api
description: Discover the live Manifold Desktop HTTP API, inspect its OpenAPI routes, or invoke a named specialist from an agent or terminal.
---

# Manifold API Skill

## Find the live desktop port first

Run `bash /path/to/manifold-api/main.sh discover` before inspecting routes or invoking a specialist. Use the copy of `main.sh` beside this file. The command reads `~/.manifold/desktop-api.json`, checks the recorded PID, and calls `GET /healthz` with the desktop token. It prints the verified base URL, including the port, on stdout.

Desktop chooses a new loopback port at launch. Use fresh discovery after a restart or a failed connection. If discovery fails, check that Manifold Desktop is running. For an explicitly selected standalone server, set `MANIFOLD_DESKTOP_BACKEND_URL` to its known base URL. This override bypasses desktop discovery and sends no desktop token.

The helper requires Bash, `curl`, and `jq`. It resolves discovery on every call and sends the token in `X-Manifold-Desktop-Token`. When making direct requests, use the discovered loopback URL and keep the token out of stdout, command arguments, and logs.

## Inspect or invoke the API

- Use `bash main.sh spec-path /api/specialists` with the helper's actual path to retrieve one route from the running server's `/openapi.json`. Inspect only the routes needed for the task. If the schema uses a generic object, check a live read response before constructing a write payload.
- Discover target names with `GET /api/specialists` and `GET /api/teams`. Return the names or fields needed for the task. Redact credentials, cookies, auth headers, and secret values.
- Invoke a named specialist with `bash main.sh run-specialist <name> '<prompt>'`. The helper posts JSON to `/agent/run?specialist=<name>` with `Accept: application/json` and prints the raw `result` text to stdout. For a direct team run, use `POST /agent/run?team=<name>` with the same request and response format. Omitting the target uses the default orchestrator.
- For a run that must survive a client disconnect, use `POST /api/chat/runs` when durable chat is available. Pass the target as a query parameter and use the returned `run_id` with `GET /api/chat/runs/{run_id}/events`. For an answer-only result from the stream, extract `data` from the `final` event.

Confirm before destructive deletes or changes to `/api/config/agentd`, unless the user already authorized the specific action.
