package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"manifold/internal/agent"
	"manifold/internal/agent/inputrequest"
	"manifold/internal/llm"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
	agenttools "manifold/internal/tools/agents"
)

// localDelegation serves direct specialist and workflow registry dispatch.
// Chat and its composites already delegate inside the current engine.
type localDelegation struct {
	engine func() *agent.Engine
}

type delegationSchema interface {
	Name() string
	JSONSchema() map[string]any
}

type localTool struct {
	schema delegationSchema
	local  *localDelegation
}

func (l *localDelegation) register(reg tools.Registry) {
	reg.Register(localTool{schema: &agenttools.AskAgentTool{}, local: l})
	reg.Register(localTool{schema: &agenttools.DelegateToTeamTool{}, local: l})
}

func (t localTool) Name() string { return t.schema.Name() }

func (t localTool) JSONSchema() map[string]any { return t.schema.JSONSchema() }

func (t localTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if t.local.engine == nil {
		return nil, errors.New("delegation unavailable")
	}
	eng := t.local.engine()
	if eng == nil {
		return nil, errors.New("delegation unavailable")
	}
	owner, _ := sandbox.UserIDFromContext(ctx)
	if owner != systemUserID {
		return nil, errors.New("invalid desktop caller")
	}
	eng.UserID = systemUserID
	eng.ProjectID, _ = sandbox.ProjectIDFromContext(ctx)
	eng.SessionID, _ = sandbox.SessionIDFromContext(ctx)
	eng.ObjectiveID, _ = sandbox.ObjectiveIDFromContext(ctx)
	meta := inputrequest.RunMetadataFromContext(ctx)
	eng.AgentDepth = meta.Depth
	eng.AgentRole = meta.Agent
	if reg := tools.DispatchRegistryFromContext(ctx); reg != nil {
		eng.Tools = reg
	}
	if tools.ProviderFromContext(ctx) == nil && eng.LLM != nil {
		ctx = tools.WithProvider(ctx, eng.LLM)
	}
	// The model may never manufacture a session or move to another project.
	// Preserve matching IDs from older workflow nodes without granting scope.
	var ids struct {
		Session   string `json:"session_id"`
		Project   string `json:"project_id"`
		Objective string `json:"objective_id"`
		Room      string `json:"room_id"`
	}
	if err := json.Unmarshal(raw, &ids); err != nil {
		return nil, errors.New("invalid delegation arguments")
	}
	room, _ := sandbox.RoomIDFromContext(ctx)
	if !sameScope(ids.Session, eng.SessionID) || !sameScope(ids.Project, eng.ProjectID) || !sameScope(ids.Objective, eng.ObjectiveID) || !sameScope(ids.Room, room) {
		return nil, errors.New("delegation must stay in the caller's scope")
	}
	payload, err := eng.DelegateTool(ctx, llm.ToolCall{ID: meta.ToolID, Name: t.Name(), Args: raw})
	if err != nil {
		return nil, err
	}
	return registryReply(t.Name(), payload)
}

func sameScope(requested, actual string) bool {
	requested = strings.TrimSpace(requested)
	return requested == "" || requested == actual
}

// Direct registry consumers read response.result, while engine callers
// consume output. Preserve the existing structured result contract.
func registryReply(name string, payload []byte) (map[string]any, error) {
	var reply map[string]any
	if err := json.Unmarshal(payload, &reply); err != nil {
		return nil, err
	}
	if reply["ok"] != true {
		return reply, nil
	}
	if name == "ask_agent" {
		reply = map[string]any{"ok": true, "to": reply["agent"], "response": map[string]any{"result": reply["output"]}}
	}
	response, _ := reply["response"].(map[string]any)
	if raw, ok := response["result"].(string); ok && strings.HasPrefix(strings.TrimSpace(raw), "{") {
		var result map[string]any
		if json.Unmarshal([]byte(raw), &result) == nil {
			response["result"] = result
		}
	}
	return reply, nil
}
