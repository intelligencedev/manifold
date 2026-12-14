package agents

import (
	"manifold/internal/agent"
	"manifold/internal/tools"
	"testing"
)

func TestDisabledToolsExcludeNestedDelegation(t *testing.T) {
	t.Parallel()
	d := NewDelegator(tools.NewRegistry(), nil, nil, 2)
	off := false
	for _, cfg := range []delegateRunConfig{{disableTools: true}, {imageGeneration: true}, {videoGeneration: true}, {}} {
		req := agent.DelegateRequest{}
		if !cfg.disableTools && !cfg.imageGeneration && !cfg.videoGeneration {
			req.EnableTools = &off
		}
		cfg.toolsReg = d.reg
		d.applyToolPolicy(&cfg, req)
		eng := d.newEngine(cfg, req, nil)
		if eng.Delegator != nil || eng.TeamDelegator != nil || len(eng.Tools.Schemas()) != 0 {
			t.Fatal("disabled tool policy admitted delegation")
		}
	}
}
