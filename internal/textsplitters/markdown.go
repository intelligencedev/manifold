package textsplitters

import (
	"regexp"
	"slices"
	"strings"
)

// MarkdownConfig configures markdown-aware splitting.
type MarkdownConfig struct {
	// Headers are the heading levels that start a section, for example "#" and
	// "##". Any heading does when it is empty.
	Headers []string
	// Within each section, group by BoundaryConfig (e.g., sentences) to target size.
	Within BoundaryConfig
}

var mdHeadingRe = regexp.MustCompile(`(?m)^(#{1,6})\s+(.+?)\s*$`)

type markdownSplitter struct{ cfg MarkdownConfig }

func newMarkdownSplitter(cfg MarkdownConfig) (Splitter, error) {
	return &markdownSplitter{cfg: cfg}, nil
}

func (m *markdownSplitter) Split(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	type segment struct{ heading, body string }
	current := segment{}
	var segments []segment
	start := 0 // of the current segment's body
	for _, match := range mdHeadingRe.FindAllStringSubmatchIndex(text, -1) {
		level := text[match[2]:match[3]]
		if len(m.cfg.Headers) > 0 && !slices.Contains(m.cfg.Headers, level) {
			continue
		}
		current.body = text[start:match[0]]
		segments = append(segments, current)
		current = segment{heading: text[match[0]:match[1]]}
		start = match[1]
	}
	current.body = text[start:]
	segments = append(segments, current)

	var chunks []string
	within := &boundarySplitter{mode: "hybrid", cfg: m.cfg.Within}
	for _, s := range segments {
		// The heading is a chunk of its own, as context for what follows.
		if heading := strings.TrimSpace(s.heading); heading != "" {
			chunks = append(chunks, heading)
		}
		if body := strings.TrimSpace(s.body); body != "" {
			chunks = append(chunks, within.Split(body)...)
		}
	}
	return chunks
}
