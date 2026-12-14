package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
)

func (e *Engine) inferenceContext(ctx context.Context) context.Context {
	if archiveFrom(ctx) == nil {
		ctx = newResultContext(ctx)
	}
	if e.SummaryEnabled {
		return llm.WithOverflowRecovery(ctx)
	}
	return ctx
}

// Retain complete batches so a comparison requested in one step stays intact.
// Archive the original immutable bytes, never a path which could be overwritten.
func compactScreenshots(ctx context.Context, msgs []llm.Message) []llm.Message {
	a := archiveFrom(ctx)
	if a == nil {
		return msgs
	}
	out := msgs
	batches := 0
	inBatch := false
	copied := false
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "tool" {
			inBatch = false
			continue
		}
		if m.BrowserEvidence || len(m.Images) == 0 || m.ToolID == "" {
			continue
		}
		if !inBatch {
			batches++
			inBatch = true
		}
		if batches <= 2 {
			continue
		}
		if !a.storeImages(m.ToolID, m.Images) {
			continue
		}
		if !copied {
			out = slices.Clone(msgs)
			copied = true
		}
		out[i].Images = nil
		out[i].Content = fmt.Sprintf("[Archived %d screenshot(s). Use tool_result_read call_id=%q, image_index starting at 0.]\n%s", len(m.Images), m.ToolID, m.Content)
	}
	return out
}

func (a *resultArchive) storeImages(id string, images []llm.GeneratedImage) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if prior, ok := a.images[id]; ok {
		return slices.EqualFunc(prior, images, func(x, y llm.GeneratedImage) bool { return x.MIMEType == y.MIMEType && bytes.Equal(x.Data, y.Data) })
	}
	size := 0
	for _, img := range images {
		size += len(img.Data)
	}
	if size > 64<<20-a.imageBytes {
		return false
	}
	if a.images == nil {
		a.images = make(map[string][]llm.GeneratedImage)
	}
	a.images[id] = images
	a.imageBytes += size
	return true
}

func (a *resultArchive) screenshot(id string, index int) (llm.GeneratedImage, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	images := a.images[id]
	if index < 0 || index >= len(images) {
		return llm.GeneratedImage{}, false
	}
	return images[index], true
}

type screenshotReference struct {
	ID    string `json:"call_id"`
	Index int    `json:"image_index"`
}

// Only attach an image when the authorized read returned a valid reference.
func restoredScreenshot(ctx context.Context, payload []byte) []llm.GeneratedImage {
	var reply struct {
		Screenshot *screenshotReference `json:"screenshot"`
	}
	a := archiveFrom(ctx)
	if a == nil || json.Unmarshal(payload, &reply) != nil || reply.Screenshot == nil {
		return nil
	}
	ref := reply.Screenshot
	if img, ok := a.screenshot(ref.ID, ref.Index); ok {
		return []llm.GeneratedImage{img}
	}
	return nil
}

// The server can reject a request below the estimated threshold. Preserve the
// current instruction, even if it precedes a long sequence of tool exchanges.
func (e *Engine) recoverOverflow(ctx context.Context, msgs []llm.Message, err error) ([]llm.Message, bool) {
	if !e.SummaryEnabled || ctx.Err() != nil || !llm.IsContextOverflow(err) {
		return msgs, false
	}
	return e.summarizeLongTurn(ctx, msgs)
}

func (e *Engine) summarizeLongTurn(ctx context.Context, msgs []llm.Message) ([]llm.Message, bool) {
	start := cacheBoundaryPrefixEnd(msgs)
	for start < len(msgs) && msgs[start].Compaction != nil {
		start++
	}
	user := latestUserMessageIndex(msgs)
	// Keep the latest output batch and at least one earlier exchange when available.
	cut := budget.ToolSafeCut(msgs, start, max(start, len(msgs)-4))
	if cut <= start || (cut == start+1 && user == start) {
		cut = budget.ToolSafeCut(msgs, start, max(start, len(msgs)-1))
	}
	if cut <= start && user > start {
		cut = budget.ToolSafeCut(msgs, start, user)
	}
	if cut <= start {
		return msgs, false
	}
	prefix, old := msgs[:start], msgs[start:cut]
	if user >= start && user < cut {
		prefix = append(slices.Clone(prefix), msgs[user])
		old = slices.Delete(slices.Clone(old), user-start, user-start+1)
	}
	if !hasUnsummarizedHistory(old) {
		return msgs, false
	}
	before := budget.EstimateTokens(msgs)
	e.emitSummaryTriggered(before, e.summaryBudget().tokenBudget, len(msgs), len(old))
	e.emitContextMetrics(ctx, msgs, ContextMetricPhaseSummarizing, nil, len(old))
	next := e.buildSummarizedMessages(ctx, prefix, old, msgs[cut:], len(msgs)-cut)
	if len(next) <= len(prefix) || !isSummaryMessage(next[len(prefix)]) || budget.EstimateTokens(next) >= before {
		return msgs, false
	}
	return next, true
}
