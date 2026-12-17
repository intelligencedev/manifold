package agentd

import (
	"context"
	"strings"

	"manifold/internal/agent"
	chatpkg "manifold/internal/agentd/chat"

	"manifold/internal/agent/memory"
	"manifold/internal/llm"
	"manifold/internal/llm/budget"
)

// prepareChatHistoryForBuild is the shared history/summary phase for live and
// durable chat runs. Both paths use the same provider-aware context policy;
// durable execution only adds its resume-specific final-message trim.
func (a *app) prepareChatHistoryForBuild(ctx context.Context, userID *int64, sessionID string, build *chatpkg.BuildResult, prompt string, currentUserPersisted bool) ([]llm.Message, *memory.SummaryResult, error) {
	if build.ImageGeneration || build.VideoGeneration {
		return nil, nil, nil
	}
	eng := build.Engine
	// A placeholder history message accounts for the same annotations used by
	// engine preparation. Only the durable path has stored the current user.
	request := agent.BuildInitialLLMMessages(eng.System, prompt, []llm.Message{{Role: "user"}})
	request = agent.AddRuntimeContextToCurrentUserMessage(request, eng.UserPromptContext)
	overhead := budget.EstimateTokens(request)
	if currentUserPersisted {
		overhead -= llm.EstimateTokens(strings.TrimSpace(prompt))
	}
	if eng.Tools != nil {
		overhead += llm.EstimateToolSchemaTokens(eng.Tools.Schemas())
	}
	history, summary, err := a.chatMemory.BuildContextForProvider(ctx, userID, sessionID, build.Engine.LLM, build.Engine.Model, memory.SummaryPolicy{
		TargetContextWindowTokens:    build.Engine.ContextWindowTokens,
		PlainTextContextWindowTokens: a.cfg.Summary.PlainTextContextWindowTokens,
		OverheadTokens:               overhead,
		InputTokenCeiling:            eng.SummaryInputTokenCeiling,
		PostCompactionPercent:        eng.SummaryPostCompactionPercent,
	})
	if err != nil {
		return nil, nil, err
	}
	// Measured in engine preparation after runtime memory and tool context are assembled.
	eng.SetSkipInitialSummarization(false)
	return history, summary, nil
}
