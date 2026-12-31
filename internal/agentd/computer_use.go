package agentd

import (
	"context"
	"errors"
	"strings"

	cu "manifold/internal/computeruse"
	"manifold/internal/computeruse/controller"
	"manifold/internal/persistence"
	"manifold/internal/realtime"
)

// DesktopRoutes is called only by the in-process desktop controller, never
// registered as a webview service, HTTP handler or general agent tool.
func (s *Server) DesktopRoutes(ctx context.Context, chat string, credentials bool) (controller.Routes, error) {
	a := s.app
	var out controller.Routes
	refused := errors.New("local chat or model configuration unavailable")
	if a == nil || a.chatStore == nil || chat == "" {
		return out, refused
	}
	sess, e := a.chatStore.GetSession(ctx, nil, chat)
	if e != nil || sess.ID != chat || sess.Kind != persistence.ChatSessionKindChat || sess.UserID != nil && *sess.UserID != systemUserID {
		return out, refused
	}
	out.Project = sess.ProjectID
	if presets := a.decisionPresets(); len(presets) > 0 {
		pref := presets[0]
		if (pref.Protocol == "systemone" || pref.Protocol == "openai") && strings.TrimSpace(pref.Endpoint) != "" {
			if _, e := decisionURL(pref.Endpoint, pref.Protocol); e == nil {
				out.Selector = pref.Endpoint
				out.SelectorProtocol = pref.Protocol
				out.SelectorModel = pref.Model
				if credentials {
					if key, err := a.decisionAPIKey(ctx, pref.APIKeySecret); err == nil {
						out.SelectorKey = key
					} else {
						out.Selector = ""
					}
				}
			}
		}
	}
	if sess.ActiveTeam != "" {
		return out, refused
	}
	name := strings.TrimSpace(sess.ActiveAgent)
	if name == "" || strings.EqualFold(name, "orchestrator") {
		c := a.cfg.LLMClient
		out.ChatModel = c.ActiveModel()
		out.Vision.DefaultModel = out.ChatModel
		out.Vision.BaseURL = strings.TrimRight(c.ActiveBaseURL(), "/")
		if credentials {
			out.Vision.APIKey = c.ActiveAPIKey()
		}
	} else if a.specStore != nil {
		get := a.specStore.GetForDisplay
		if credentials {
			get = a.specStore.GetByName
		}
		sp, ok, e := get(ctx, systemUserID, name)
		if e != nil {
			return controller.Routes{}, refused
		}
		if ok && !sp.Paused {
			if credentials {
				sp = a.resolveAgentAPIKey(ctx, systemUserID, sp)
				if sp.APIKeySecret != "" && sp.APIKey == "" {
					return controller.Routes{}, refused
				}
				out.Vision.APIKey = sp.APIKey
			}
			out.ChatModel = sp.Model
			out.Vision.BaseURL = strings.TrimRight(strings.TrimSpace(sp.BaseURL), "/")
			out.Vision.DefaultModel = sp.Model
		}
	}
	if profileID := cu.VisionProfileID(); profileID != "" {
		if prof, ok := findRealtimeProfile(a.realtimeConfig(), profileID); ok &&
			prof.Adapter == realtime.AdapterLlamaCPPOmni &&
			strings.TrimSpace(prof.Endpoint) != "" {
			out.Vision.APIKey = ""
			if credentials && strings.TrimSpace(prof.APIKeySecret) != "" {
				key := a.resolveTTSAPIKey(ctx, systemUserID, strings.TrimSpace(prof.APIKeySecret))
				if key == "" {
					return controller.Routes{}, refused
				}
				out.Vision.APIKey = key
			}
			out.Vision.BaseURL = strings.TrimRight(strings.TrimSpace(prof.Endpoint), "/")
			model := strings.TrimSpace(prof.Model)
			if model == "" {
				model = strings.TrimSpace(prof.Name)
			}
			if model == "" {
				model = "minicpm-o"
			}
			out.Vision.DefaultModel = model
		}
	}
	return out, nil
}
