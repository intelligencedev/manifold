package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/signals"
	"manifold/internal/tools"
)

const (
	resultReadName     = "tool_result_read"
	resultPageRunes    = 8192
	maxResultPageRunes = 32768
	defaultSearchLimit = 20
	maxSearchContext   = 5
	defaultSearchCtx   = 1
	// Archived payloads are usually JSON, so a whole result is often one line.
	// Longer lines are reported as windows around each match.
	maxSearchLineBytes = 1000
	searchWindowBytes  = 300
)

type resultArchiveKey struct{}
type resultArchive struct {
	mu         sync.RWMutex
	entries    map[string]archivedResult
	images     map[string][]llm.GeneratedImage
	imageBytes int
	bytes      int
}
type archivedResult struct{ Text, Preview string }

func newResultContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, resultArchiveKey{}, &resultArchive{entries: make(map[string]archivedResult)})
}
func archiveFrom(ctx context.Context) *resultArchive {
	if ctx == nil {
		return nil
	}
	a, _ := ctx.Value(resultArchiveKey{}).(*resultArchive)
	return a
}

// Keep the original tool payload, before model-facing clipping. When the bound
// is reached leave later results on the ordinary history path.
func (a *resultArchive) put(id string, r archivedResult) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.entries[id]; ok {
		return false
	}
	if a.bytes+len(r.Text) > 16<<20 {
		return false
	}
	a.entries[id] = r
	a.bytes += len(r.Text)
	return true
}
func (a *resultArchive) get(id string) (archivedResult, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	r, ok := a.entries[id]
	return r, ok
}
func (e *Engine) archiveResult(ctx context.Context, tc llm.ToolCall, text string) bool {
	a := archiveFrom(ctx)
	if a == nil || tc.ID == "" || tc.Name == resultReadName || len(text) < 4096 {
		return false
	}
	preview, _ := budget.TruncateMiddle(text, 480, func(int) string { return " … " })
	var status struct {
		ExitCode *int `json:"exit_code"`
	}
	_ = json.Unmarshal([]byte(text), &status)
	detail := ""
	if status.ExitCode != nil {
		detail = fmt.Sprintf(" exit_code=%d", *status.ExitCode)
	}
	r := archivedResult{text, fmt.Sprintf("[%s%s; %s call_id=%q for exact output]\n%s", tc.Name, detail, resultReadName, tc.ID, preview)}
	if !a.put(tc.ID, r) {
		return false
	}
	if err := e.saveCheckpoint(ctx, "result-archive:"+tc.ID, r); err != nil {
		// Avoid emitting a recovery handle that cannot survive a durable replay.
		a.mu.Lock()
		delete(a.entries, tc.ID)
		a.bytes -= len(text)
		a.mu.Unlock()
		return false
	}
	return true
}
func (a *resultArchive) Name() string { return resultReadName }
func (a *resultArchive) JSONSchema() map[string]any {
	return map[string]any{
		"name":        resultReadName,
		"description": "Recover an archived screenshot by call_id and zero-based image_index, read an exact text page from an earlier tool result in this run (with configurable max_chars), or search inside it without re-running the tool. Continue at next_offset (Unicode characters).",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"call_id":       map[string]any{"type": "string", "description": "Tool call ID from the archived preview."},
				"image_index":   map[string]any{"type": "integer", "minimum": 0, "description": "Zero-based index of an archived screenshot."},
				"offset":        map[string]any{"type": "integer", "minimum": 0, "description": "Zero-based Unicode character offset for paging."},
				"max_chars":     map[string]any{"type": "integer", "minimum": 1, "maximum": maxResultPageRunes, "description": "Maximum Unicode characters to return per page (defaults to 8192)."},
				"search":        map[string]any{"type": "string", "description": "Optional literal substring (or Go regex when regex=true) to find inside the archived result. Each match carries an offset to continue reading from."},
				"regex":         map[string]any{"type": "boolean", "description": "Interpret search as a Go regular expression (case-insensitive unless (?-i) is used)."},
				"context_lines": map[string]any{"type": "integer", "minimum": 0, "maximum": maxSearchContext, "description": "Lines of surrounding context per search match (defaults to 1)."},
			},
			"required": []string{"call_id"},
		},
	}
}
func (a *resultArchive) Call(_ context.Context, raw json.RawMessage) (any, error) {
	var req struct {
		ID           string `json:"call_id"`
		Offset       int    `json:"offset"`
		MaxChars     int    `json:"max_chars"`
		ImageIndex   int    `json:"image_index"`
		Search       string `json:"search"`
		Regex        bool   `json:"regex"`
		ContextLines *int   `json:"context_lines"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if _, ok := a.screenshot(req.ID, req.ImageIndex); ok {
		return map[string]any{"screenshot": screenshotReference{req.ID, req.ImageIndex}}, nil
	}
	r, ok := a.get(req.ID)
	if !ok {
		return nil, fmt.Errorf("unknown tool result in this run")
	}
	maxChars := req.MaxChars
	if maxChars <= 0 {
		maxChars = resultPageRunes
	}
	if maxChars > maxResultPageRunes {
		maxChars = maxResultPageRunes
	}
	if req.Search != "" {
		ctxLines := defaultSearchCtx
		if req.ContextLines != nil {
			ctxLines = min(max(*req.ContextLines, 0), maxSearchContext)
		}
		return searchArchivedResult(r.Text, req.Search, req.Regex, ctxLines, maxChars)
	}
	text := []rune(r.Text)
	if req.Offset < 0 || req.Offset > len(text) {
		return nil, fmt.Errorf("offset outside result")
	}
	end := req.Offset + min(maxChars, len(text)-req.Offset)
	return map[string]any{
		"text":            string(text[req.Offset:end]),
		"next_offset":     end,
		"total_chars":     len(text),
		"remaining_chars": len(text) - end,
		"done":            end == len(text),
	}, nil
}

type archivedSearchMatch struct {
	Line   int    `json:"line"`
	Offset int    `json:"offset"`
	Text   string `json:"text"`
}

func searchArchivedResult(rawText, query string, useRegex bool, ctxLines, maxChars int) (map[string]any, error) {
	pattern := query
	if !useRegex {
		pattern = regexp.QuoteMeta(query)
	}
	re, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid search regex: %w", err)
	}
	lines := strings.Split(rawText, "\n")
	matches := make([]archivedSearchMatch, 0)
	totalMatches, usedChars, lineOffset := 0, 0, 0
	truncated := false
	for i, line := range lines {
		long := len(line) > maxSearchLineBytes
		limit := 1
		if long {
			limit = -1
		}
		covered := 0
		for _, loc := range re.FindAllStringIndex(line, limit) {
			if long && loc[0] < covered {
				continue // already visible in the previous window
			}
			var snippet string
			if long {
				snippet, covered = searchWindow(line, loc[0], loc[1])
			} else {
				snippet = searchLines(lines, i, ctxLines)
			}
			totalMatches++
			chars := utf8.RuneCountInString(snippet)
			if chars > maxChars {
				snippet = string([]rune(snippet)[:maxChars])
				chars = maxChars
			}
			if truncated || len(matches) >= defaultSearchLimit || (len(matches) > 0 && usedChars+chars > maxChars) {
				truncated = true
				continue
			}
			usedChars += chars
			matches = append(matches, archivedSearchMatch{
				Line:   i + 1,
				Offset: lineOffset + utf8.RuneCountInString(line[:loc[0]]),
				Text:   snippet,
			})
		}
		lineOffset += utf8.RuneCountInString(line) + 1
	}
	return map[string]any{
		"matches":       matches,
		"total_matches": totalMatches,
		"total_chars":   lineOffset - 1,
		"truncated":     truncated,
	}, nil
}

// searchLines returns line i with its neighbours, cutting long neighbours short.
func searchLines(lines []string, i, ctxLines int) string {
	out := make([]string, 0, 2*ctxLines+1)
	for _, line := range lines[max(0, i-ctxLines):min(len(lines), i+ctxLines+1)] {
		if len(line) > maxSearchLineBytes {
			line = line[:runeStart(line, maxSearchLineBytes)] + "…"
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// searchWindow returns the text around line[start:end] and the byte where the
// window stops.
func searchWindow(line string, start, end int) (string, int) {
	lo := runeStart(line, start-searchWindowBytes)
	hi := runeStart(line, min(end, start+maxSearchLineBytes)+searchWindowBytes)
	return line[lo:hi], hi
}

// runeStart moves i back to the start of the rune it falls in.
func runeStart(s string, i int) int {
	i = min(max(i, 0), len(s))
	for i > 0 && i < len(s) && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

func (e *Engine) resultRegistry(ctx context.Context) tools.Registry {
	a := archiveFrom(ctx)
	if a != nil {
		a.mu.RLock()
		ready := len(a.entries) > 0 || len(a.images) > 0
		a.mu.RUnlock()
		if ready {
			return tools.NewOverlayRegistry(e.Tools, a)
		}
	}
	return e.Tools
}

// Keep the latest tool batch intact. Older originals remain in the run archive
// even if the harness has already shortened their history messages. It also
// returns the estimated make-up of the request it prepared.
func (e *Engine) providerToolView(ctx context.Context, msgs []llm.Message, schemas []llm.ToolSchema) ([]llm.Message, RequestTokenEstimates) {
	view := e.lexMinifyForProvider(ctx, msgs)
	last := -1
	for i := range msgs {
		if len(msgs[i].ToolCalls) > 0 {
			last = i
		}
	}
	a := archiveFrom(ctx)
	view = slices.Clone(view)
	var fresh, replayed, args, saved int
	readIDs := map[string]bool{}
	for i, m := range msgs {
		for _, tc := range m.ToolCalls {
			args += llm.EstimateTokens(string(tc.Args))
			if tc.Name == resultReadName {
				readIDs[tc.ID] = true
			}
		}
		if m.Role != "tool" {
			continue
		}
		if readIDs[m.ToolID] {
			view[i].Content = m.Content
		}
		if i < last && a != nil && len(m.Images) == 0 && len(m.Videos) == 0 {
			if r, ok := a.get(m.ToolID); ok {
				before := view[i].Content
				view[i].Content = r.Preview
				saved += max(0, llm.EstimateTokens(before)-llm.EstimateTokens(r.Preview))
			}
		}
		size := llm.EstimateTokens(view[i].Content)
		if i > last {
			fresh += size
		} else {
			replayed += size
		}
	}
	est := RequestTokenEstimates{Schemas: llm.EstimateToolSchemaTokens(schemas), Arguments: args, FreshResults: fresh, ReplayedResults: replayed, CompactionSavings: saved}
	for _, m := range view {
		est.Images += llm.EstimateImageTokens(m.Images)
	}
	e.emitProviderMetrics(ctx, view, est)
	return view, est
}

// withComposition attaches the request estimate to the context of the
// provider call it describes, so the attempt record carries it.
func withComposition(ctx context.Context, est RequestTokenEstimates) context.Context {
	return signals.WithComposition(ctx, signals.Composition{
		Estimated:           true,
		Images:              int64(est.Images),
		ToolSchemas:         int64(est.Schemas),
		ToolArguments:       int64(est.Arguments),
		FreshToolResults:    int64(est.FreshResults),
		ReplayedToolResults: int64(est.ReplayedResults),
		SavedToolResults:    int64(est.CompactionSavings),
	})
}
