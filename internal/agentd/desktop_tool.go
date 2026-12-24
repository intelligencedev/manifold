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
	"manifold/internal/agents"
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

// mayControlDesktop reports whether the agent a message is for was given control
// of other apps. Teams never are, and an agent that cannot be read is refused.
func (a *app) mayControlDesktop(ctx context.Context, owner int64, target chatDispatchTarget) bool {
	if a.specStore == nil || target.TeamName != "" {
		return false
	}
	name := target.AgentName
	if name == "" || strings.EqualFold(name, agents.OrchestratorName) {
		name = agents.OrchestratorName
	}
	sp, ok, err := a.specStore.GetForDisplay(ctx, owner, name)
	return err == nil && ok && sp.DesktopControl
}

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

// attach gives the engine the desktop tool if this chat may use it. Call the
// result when the engine has finished: it shows the chat if the tool was used.
func (h *desktopHost) attach(eng *agent.Engine, req chatRunRequest) (finish func()) {
	d := h.current.Load()
	if d == nil || !req.DesktopLocal || req.SessionID == "" || chromeOnly(req) || req.SkillID != "" || req.RoomID != "" || req.Image || eng == nil || eng.Tools == nil {
		return func() {}
	}
	tool := &desktopTool{chat: req.SessionID, model: eng.Model, run: d.RunChat, stops: d.Stops, seen: d.Stops()}
	eng.Tools = tools.NewOverlayRegistry(eng.Tools, tool)
	eng.System += "\nPrefer Chrome DevTools MCP or Manifold browser tools for general web browsing, DOM reading, and web forms in Chrome. For user requests to operate native Mac apps (or when the user explicitly names a Mac app to control), use desktop_control directly with the complete user request for one app, including verification. Do not issue separate preliminary inspection calls unless the user requested inspection alone. Never substitute shell, scripts or other tools for desktop actions. Never repeat a dispatched irreversible action unless visual evidence proves it did not take effect. Report the verified step count and summary returned by desktop_control. If the user stops desktop control, end the task there: do not try again and do not continue it with another tool. Say what was done and wait for the user."
	if d.DirectChat() {
		eng.System += " Desktop actions execute immediately without a confirmation prompt. Act on the user's request directly and preserve any draft-only or stop-before-submission constraints."
	} else {
		eng.System += " Only the user can approve irreversible actions in the desktop panel."
	}
	return func() { tool.finish(d.ComeBack) }
}

type desktopTool struct {
	chat, model string
	run         func(context.Context, string, string, string, uint64) (controller.Status, error)
	stops       func() uint64
	seen        uint64 // The stop count when this message began.
	mu          sync.Mutex
	dispatched  map[string]controller.Status
	denied      bool
	used        bool
}

// finish shows the chat again, once, if this message used another app.
func (t *desktopTool) finish(comeBack func(chat string)) {
	t.mu.Lock()
	used := t.used
	t.used = false
	t.mu.Unlock()
	if used {
		comeBack(t.chat)
	}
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
	// The tool lives for one message, so a stop holds until the user's next one.
	if t.stops() != t.seen {
		return nil, errors.New(userStopped)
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
	t.used = true
	status, err := t.run(ctx, chat, t.model, goal, t.seen)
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
	result := desktopResult(status, false)
	if t.stops() != t.seen {
		result["stopped_by_user"] = true
		result["retry"] = false
		result["instruction"] = userStopped
		if !status.Verified {
			result["status"] = "stopped"
			result["summary"] = "The user stopped this task before it finished."
		}
	}
	return result, nil
}

const userStopped = "The user stopped desktop control. This is final until their next message: do not call desktop_control again and do not continue the task with another tool. What already happened in the app was not undone. Tell the user what was done, and wait."

func desktopResult(s controller.Status, prior bool) map[string]any {
	result := map[string]any{
		"verified":             s.Verified,
		"status":               s.Phase,
		"summary":              s.Case,
		"steps":                s.Step,
		"actions_sent":         s.Actions,
		"vision_calls":         s.Plans,
		"images":               s.Images,
		"submission_attempted": len(s.DispatchedEffects) > 0,
		"dispatched_effects":   s.DispatchedEffects,
		"retry":                len(s.DispatchedEffects) == 0 && !s.Verified && s.Phase != "denied" && s.Phase != "stopped" && s.Phase != "needs permission" && s.Phase != "unverified" && s.Phase != "previewed",
	}
	switch s.Phase {
	case "unverified":
		result["instruction"] = "The task may be complete, but no picture of the app confirmed it. Tell the user so. Do not report it as verified and do not repeat it."
		if s.Actions == 0 {
			result["instruction"] = "No action was sent to the app, so nothing in it was opened, entered or changed by this task, whatever the summary claims. At most the summary describes what the app already showed. Tell the user so and do not present it as work done."
		}
	case "previewed":
		result["instruction"] = "Dry run is on, so the actions were only shown and nothing in the app changed. Tell the user so."
	}
	if s.PictureProblem != "" {
		result["picture_problem"] = "The last look at the app came without a picture, so nothing in it was confirmed by sight. The user can take a test picture in Manifold under Settings, Reach."
	}
	if prior {
		result["status"] = "No new action. This exact task already dispatched an irreversible effect during this turn."
		result["previous_status"] = s.Phase
		result["previous_verified"] = s.Verified
		result["verified"] = false
		result["steps"] = 0
		result["actions_sent"] = 0
		result["vision_calls"], result["images"] = 0, 0
	}
	return result
}
