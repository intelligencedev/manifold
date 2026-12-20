package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"manifold/internal/agent"
	"manifold/internal/computeruse"
	"manifold/internal/computeruse/controller"
	"manifold/internal/desktopauth"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
)

type desktopHost struct {
	current atomic.Pointer[controller.Desktop]
	tickets sync.Map
}

func (s *Server) BindDesktop(d *controller.Desktop) { s.app.desktopControl.current.Store(d) }

// A serialized chat request cannot grant itself desktop access. Queue workers
// redeem one short-lived, process-local ticket before attaching the tool.
func (h *desktopHost) issue(req chatRunRequest) string {
	if !req.DesktopLocal || req.SessionID == "" || h.current.Load() == nil {
		return ""
	}
	id, err := desktopauth.GenerateToken()
	if err != nil {
		return ""
	}
	h.tickets.Store(id, req.SessionID)
	time.AfterFunc(time.Minute, func() { h.tickets.Delete(id) })
	return id
}

func (h *desktopHost) claim(id, chat string) bool {
	v, ok := h.tickets.LoadAndDelete(id)
	return id != "" && ok && v == chat
}

func (h *desktopHost) attach(eng *agent.Engine, req chatRunRequest) {
	d := h.current.Load()
	if d == nil || !req.DesktopLocal || req.SessionID == "" || chromeOnly(req) || req.SkillID != "" || req.RoomID != "" || req.Image || eng == nil || eng.Tools == nil || len(eng.Tools.Schemas()) == 0 {
		return
	}
	eng.Tools = tools.NewOverlayRegistry(eng.Tools, &desktopTool{chat: req.SessionID, model: eng.Model, run: d.RunChat})
	eng.System += "\nPrefer Chrome DevTools MCP or Manifold browser tools for general web browsing, DOM reading, and web forms in Chrome. For user requests to operate native Mac apps (or when the user explicitly names a Mac app to control), use desktop_control directly with the complete user request for one app, including verification. Do not issue separate preliminary inspection calls unless the user requested inspection alone. Never substitute shell, scripts or other tools for desktop actions. Never repeat a dispatched irreversible action unless visual evidence proves it did not take effect. Report the verified step count and summary returned by desktop_control."
	if d.DirectChat() {
		eng.System += " Desktop actions execute immediately without a confirmation prompt. Act on the user's request directly and preserve any draft-only or stop-before-submission constraints."
	} else {
		eng.System += " Only the user can approve irreversible actions in the desktop panel."
	}
}

type desktopTool struct {
	chat, model string
	run         func(context.Context, string, string, string) (controller.Status, error)
	mu          sync.Mutex
	dispatched  map[string]controller.Status
	denied      bool
}

func (*desktopTool) Name() string { return "desktop_control" }

func (*desktopTool) JSONSchema() map[string]any {
	return map[string]any{
		"title":       "Control Mac desktop",
		"description": "Perform a requested task in a Mac app using autonomous background control. The vision model observes full window screenshots and accessibility trees, takes actions, and verifies the outcome. Include the complete requested outcome for the selected application in one task. Preserve user-supplied literals and constraints exactly.",
		"parameters": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"app", "task"},
			"properties": map[string]any{
				"app":  map[string]any{"type": "string", "description": "Application name or bundle ID, e.g. Safari or Calculator"},
				"task": map[string]any{"type": "string", "description": "Natural language outcome, e.g. calculate 2 + 6"},
			},
		},
	}
}

func (t *desktopTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		App  string `json:"app"`
		Task string `json:"task"`
	}
	chat, ok := sandbox.SessionIDFromContext(ctx)
	if !ok || chat != t.chat || ctx.Err() != nil {
		return nil, errors.New("desktop requires the originating active chat")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if !json.Valid(raw) || dec.Decode(&args) != nil || strings.TrimSpace(args.App) == "" || len(args.App) > 255 || strings.ContainsAny(args.App, ":\r\n\"") || strings.TrimSpace(args.Task) == "" {
		return nil, errors.New("provide app and task only")
	}
	app := strings.TrimSpace(args.App)
	task := strings.TrimSpace(args.Task)
	goal := app + ": " + task

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.denied {
		return nil, errors.New("The user denied desktop access for this request.")
	}
	// Prevent accidental duplicate re-execution of the exact same task on the
	// same app only after an irreversible effect was actually dispatched.
	taskKey := strings.ToLower(task)
	if len(t.dispatched) > 0 {
		if bundle, err := computeruse.ResolveApp(app); err == nil {
			if previous, found := t.dispatched[bundle+"\x00"+taskKey]; found {
				return desktopResult(previous, true), nil
			}
		}
	}
	status, err := t.run(ctx, chat, t.model, goal)
	if err != nil {
		status.Phase = err.Error()
	}
	if len(status.DispatchedEffects) > 0 && status.Bundle != "" {
		if t.dispatched == nil {
			t.dispatched = map[string]controller.Status{}
		}
		t.dispatched[status.Bundle+"\x00"+taskKey] = status
	}
	t.denied = status.Phase == "denied"
	return desktopResult(status, false), nil
}

func desktopResult(s controller.Status, prior bool) map[string]any {
	result := map[string]any{
		"verified":             s.Verified,
		"status":               s.Phase,
		"summary":              s.Case,
		"steps":                s.Step,
		"vision_calls":         s.Plans,
		"images":               s.Images,
		"submission_attempted": len(s.DispatchedEffects) > 0,
		"dispatched_effects":   s.DispatchedEffects,
		"retry":                len(s.DispatchedEffects) == 0 && !s.Verified && s.Phase != "denied" && s.Phase != "stopped",
	}
	if prior {
		result["status"] = "No new action. This exact task already dispatched an irreversible effect during this turn."
		result["previous_status"] = s.Phase
		result["previous_verified"] = s.Verified
		result["verified"] = false
		result["steps"] = 0
		result["vision_calls"], result["images"] = 0, 0
	}
	return result
}
