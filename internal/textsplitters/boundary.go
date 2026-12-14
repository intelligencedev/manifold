package textsplitters

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// BoundaryConfig controls sentence/paragraph/hybrid splitters.
type BoundaryConfig struct {
	Unit      Unit      // chars or tokens for target size
	Size      int       // target size; if <=0 default to 500
	Overlap   int       // optional overlap in same unit (best-effort)
	Tokenizer Tokenizer // used when Unit==tokens
}

var (
	sentRe      = regexp.MustCompile(`[^.!?]*[.!?]+|[^.!?]+$`)
	paragraphRe = regexp.MustCompile(`\n\s*\n+`)
)

func sentencesOf(text string) []string {
	parts := sentRe.FindAllString(strings.TrimSpace(text), -1)
	// trim spaces
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func paragraphsOf(text string) []string {
	// split on blank line
	raw := paragraphRe.Split(strings.TrimSpace(text), -1)
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func measure(text string, unit Unit, tok Tokenizer) int {
	if unit == UnitTokens {
		if tok == nil {
			tok = WhitespaceTokenizer{}
		}
		return len(tok.Tokenize(text))
	}
	return utf8.RuneCountInString(text)
}

func clipOverlapTail(chunk string, want int, unit Unit, tok Tokenizer) string {
	if want <= 0 || chunk == "" {
		return ""
	}
	if unit == UnitTokens {
		if tok == nil {
			tok = WhitespaceTokenizer{}
		}
		toks := tok.Tokenize(chunk)
		if want >= len(toks) {
			return chunk
		}
		return tok.Detokenize(toks[len(toks)-want:])
	}
	start := len(chunk)
	for want > 0 && start > 0 {
		_, width := utf8.DecodeLastRuneInString(chunk[:start])
		start -= width
		want--
	}
	return chunk[start:]
}

func groupByTarget(units []string, cfg BoundaryConfig) []string {
	size := cfg.Size
	if size <= 0 {
		size = 500
	}
	var chunks []string
	var current strings.Builder
	var used int
	for _, unit := range units {
		if unit == "" {
			continue
		}
		width := measure(unit, cfg.Unit, cfg.Tokenizer)
		if current.Len() > 0 {
			combined := used + 1 + width
			if cfg.Unit == UnitTokens {
				// A tokenizer may merge across the separator.
				combined = measure(current.String()+"\n"+unit, cfg.Unit, cfg.Tokenizer)
			}
			if combined <= size {
				current.WriteByte('\n')
				current.WriteString(unit)
				used = combined
				continue
			}
			previous := current.String()
			chunks = append(chunks, previous)
			current.Reset()
			// An indivisible unit can exceed the target. Overlap should never
			// compound that excess or carry the entire history into later chunks.
			room := size - width
			if cfg.Unit != UnitTokens {
				room--
			}
			tail := clipOverlapTail(previous, min(cfg.Overlap, room), cfg.Unit, cfg.Tokenizer)
			if tail != "" {
				candidate := tail + "\n" + unit
				if n := measure(candidate, cfg.Unit, cfg.Tokenizer); n <= size {
					current.WriteString(candidate)
					used = n
					continue
				}
			}
		}
		current.WriteString(unit)
		used = width
	}
	if current.Len() > 0 {
		chunks = append(chunks, current.String())
	}
	return chunks
}

type boundarySplitter struct {
	mode string // "sent"|"para"|"hybrid"
	cfg  BoundaryConfig
}

func newSentenceSplitter(cfg BoundaryConfig) (Splitter, error) {
	return &boundarySplitter{mode: "sent", cfg: cfg}, nil
}
func newParagraphSplitter(cfg BoundaryConfig) (Splitter, error) {
	return &boundarySplitter{mode: "para", cfg: cfg}, nil
}
func newHybridSplitter(cfg BoundaryConfig) (Splitter, error) {
	return &boundarySplitter{mode: "hybrid", cfg: cfg}, nil
}

func (s *boundarySplitter) Split(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var units []string
	switch s.mode {
	case "para":
		units = paragraphsOf(text)
	case "hybrid":
		// First by paragraphs, then flatten to sentences for very large paragraphs
		paras := paragraphsOf(text)
		for _, p := range paras {
			if measure(p, s.cfg.Unit, s.cfg.Tokenizer) > s.cfg.Size*2 && s.cfg.Size > 0 {
				units = append(units, sentencesOf(p)...)
			} else {
				units = append(units, p)
			}
		}
	default:
		units = sentencesOf(text)
	}
	return groupByTarget(units, s.cfg)
}

// Rolling windows of N sentences
type RollingConfig struct {
	Window int // number of sentences per chunk
	Step   int // advance by Step sentences (default 1)
}

type rollingSentenceSplitter struct{ cfg RollingConfig }

func newRollingSentenceSplitter(cfg RollingConfig) (Splitter, error) {
	return &rollingSentenceSplitter{cfg: cfg}, nil
}

func (s *rollingSentenceSplitter) Split(text string) []string {
	ss := sentencesOf(text)
	if len(ss) == 0 {
		return nil
	}
	n := s.cfg.Window
	if n <= 0 {
		n = 3
	}
	step := s.cfg.Step
	if step <= 0 {
		step = 1
	}
	var out []string
	for i := 0; i < len(ss); i += step {
		j := min(i+n, len(ss))
		if i >= j {
			break
		}
		out = append(out, strings.Join(ss[i:j], " "))
		if j == len(ss) {
			break
		}
	}
	return out
}
