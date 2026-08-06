package zeromem

import (
	"regexp"
	"strings"
)

// EntityKind classifies extracted entities. Dates, numbers, quotes, URLs, and
// emails are typed so answer calibration can select type-compatible
// candidates.
type EntityKind int

const (
	EntityNamed EntityKind = iota
	EntityDate
	EntityNumber
	EntityQuote
	EntityURL
	EntityEmail
)

// Entity is a non-generative extraction from a trace unit.
type Entity struct {
	Display string
	Canon   string
	Kind    EntityKind
}

func newEntity(display string, kind EntityKind) Entity {
	display = strings.TrimSpace(display)
	return Entity{Display: display, Canon: canon(display), Kind: kind}
}

// canon lowercases and strips possessive suffixes for stable entity identity.
func canon(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		w = strings.ToLower(w)
		words[i] = strings.TrimSuffix(w, "'s")
	}
	return strings.Join(words, " ")
}

// EntityExtractor is the NER seam. The paper uses spaCy; anything
// non-generative qualifies. Swap in an ONNX NER or a code-aware extractor via
// this interface when quality matters.
type EntityExtractor interface {
	Extract(text string) []Entity
}

// HeuristicNER extracts entities with regex and capitalization heuristics.
type HeuristicNER struct{}

const months = `January|February|March|April|May|June|July|August|September|October|November|December|Jan|Feb|Mar|Apr|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec`

var (
	reURL          = regexp.MustCompile(`https?://\S+`)
	reEmail        = regexp.MustCompile(`[\w.+-]+@[\w-]+\.[\w.-]+`)
	reISODate      = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b`)
	reMonthDayYear = regexp.MustCompile(`\b(?:` + months + `)\.?\s+\d{1,2}(?:st|nd|rd|th)?(?:,?\s+\d{4})?\b`)
	reDayMonthYear = regexp.MustCompile(`\b\d{1,2}(?:st|nd|rd|th)?\s+(?:` + months + `)\.?(?:\s+\d{4})?\b`)
	reMonthYear    = regexp.MustCompile(`\b(?:` + months + `)\.?\s+\d{4}\b`)
	reYear         = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)
	reNumber       = regexp.MustCompile(`[$€£]?\b\d+(?:[,.]\d+)*%?`)
	reQuote        = regexp.MustCompile(`"([^"]{2,120})"`)
)

// sentenceStartNoise reports words that are capitalized at sentence start but
// are rarely entities.
func sentenceStartNoise(w string) bool {
	lower := strings.ToLower(w)
	if isStopword(lower) {
		return true
	}
	switch lower {
	case "hi", "hey", "hello", "thanks", "thank", "sure", "maybe", "sometimes",
		"today", "yesterday", "tomorrow", "last", "next", "first", "finally",
		"anyway", "actually", "honestly", "recently", "everyone", "someone",
		"nothing", "everything", "please", "sorry", "great", "good", "right":
		return true
	}
	return false
}

func isCapWord(w string) bool {
	if w == "" {
		return false
	}
	runes := []rune(w)
	if !isUpper(runes[0]) {
		return false
	}
	for _, r := range runes {
		if !isAlnum(r) && r != '\'' && r != '-' && r != '.' {
			return false
		}
	}
	return true
}

func isUpper(r rune) bool {
	return 'A' <= r && r <= 'Z'
}

func isConnector(w string) bool {
	switch w {
	case "of", "the", "and", "de", "da", "di", "van", "von", "la", "le":
		return true
	}
	return false
}

func (HeuristicNER) capitalizedSpans(sentence string, out *[]Entity) {
	raw := strings.Fields(sentence)
	words := make([]string, len(raw))
	for i, w := range raw {
		words[i] = strings.TrimFunc(w, func(r rune) bool {
			return !isAlnum(r) && r != '\'' && r != '-' && r != '.'
		})
	}
	i := 0
	for i < len(words) {
		w := words[i]
		if w == "" || !isCapWord(w) {
			i++
			continue
		}
		span := []string{w}
		j := i + 1
		for j < len(words) {
			next := words[j]
			if next != "" && isCapWord(next) {
				span = append(span, next)
				j++
			} else if isConnector(next) && j+1 < len(words) && isCapWord(words[j+1]) {
				span = append(span, next, words[j+1])
				j += 2
			} else {
				break
			}
		}
		atSentenceStart := i == 0
		var keep bool
		if atSentenceStart && len(span) == 1 {
			keep = !sentenceStartNoise(span[0]) && len(span[0]) > 2
		} else {
			for _, sw := range span {
				if !sentenceStartNoise(sw) {
					keep = true
					break
				}
			}
		}
		if keep {
			display := strings.TrimRight(strings.Join(span, " "), ".")
			if display != "" {
				*out = append(*out, newEntity(display, EntityNamed))
			}
		}
		if j > i {
			i = j
		} else {
			i++
		}
	}
}

// Extract runs the pattern passes (each masking its matches so later passes do
// not re-extract fragments) and then the capitalized-span pass.
func (n HeuristicNER) Extract(text string) []Entity {
	var out []Entity
	masked := text

	take := func(rx *regexp.Regexp, kind EntityKind) {
		for _, m := range rx.FindAllString(text, -1) {
			out = append(out, newEntity(m, kind))
		}
		masked = rx.ReplaceAllString(masked, " ")
	}
	take(reURL, EntityURL)
	take(reEmail, EntityEmail)
	take(reISODate, EntityDate)

	// Date passes run on the masked text so numbers inside dates are not
	// re-extracted.
	for _, rx := range []*regexp.Regexp{reMonthDayYear, reDayMonthYear, reMonthYear} {
		for _, m := range rx.FindAllString(masked, -1) {
			out = append(out, newEntity(m, EntityDate))
		}
		masked = rx.ReplaceAllString(masked, " ")
	}
	for _, m := range reYear.FindAllString(masked, -1) {
		out = append(out, newEntity(m, EntityDate))
	}
	masked = reYear.ReplaceAllString(masked, " ")

	for _, m := range reNumber.FindAllString(masked, -1) {
		if len(m) > 1 || (m >= "2" && m <= "9") {
			out = append(out, newEntity(m, EntityNumber))
		}
	}
	for _, c := range reQuote.FindAllStringSubmatch(text, -1) {
		out = append(out, newEntity(c[1], EntityQuote))
	}
	for _, sentence := range splitSentences(masked) {
		n.capitalizedSpans(sentence, &out)
	}
	return out
}
