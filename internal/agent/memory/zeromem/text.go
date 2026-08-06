package zeromem

import "strings"

// tokenize lowercases and splits on non-alphanumeric boundaries, keeping
// intra-word apostrophes.
func tokenize(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return !isAlnum(r) && r != '\''
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.Trim(strings.ToLower(f), "'")
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// contentTokens drops stopwords and single characters.
func contentTokens(text string) []string {
	toks := tokenize(text)
	out := make([]string, 0, len(toks))
	for _, t := range toks {
		if !isStopword(t) && len(t) > 1 {
			out = append(out, t)
		}
	}
	return out
}

// splitSentences is a naive splitter: terminator followed by whitespace, or
// newline. Periods inside tokens (e.g. "v2.5") do not split.
func splitSentences(text string) []string {
	var out []string
	start := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		terminal := c == '\n'
		if !terminal && (c == '.' || c == '!' || c == '?') {
			terminal = i+1 >= len(text) || isSpaceByte(text[i+1])
		}
		if terminal {
			if s := strings.TrimSpace(text[start : i+1]); s != "" {
				out = append(out, s)
			}
			start = i + 1
		}
	}
	if tail := strings.TrimSpace(text[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

func isAlnum(r rune) bool {
	return r == '_' || ('0' <= r && r <= '9') || ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || r > 127
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isStopword(w string) bool {
	_, ok := stopwords[w]
	return ok
}

var stopwords = func() map[string]struct{} {
	words := []string{
		"a", "an", "the", "and", "or", "but", "if", "then", "else", "when", "while", "of", "at",
		"by", "for", "with", "about", "against", "between", "into", "through", "during", "before",
		"after", "above", "below", "to", "from", "up", "down", "in", "out", "on", "off", "over",
		"under", "again", "further", "once", "here", "there", "where", "why", "how", "all", "any",
		"both", "each", "few", "more", "most", "other", "some", "such", "no", "nor", "not", "only",
		"own", "same", "so", "than", "too", "very", "can", "will", "just", "should", "now", "i",
		"me", "my", "myself", "we", "our", "ours", "you", "your", "yours", "he", "him", "his",
		"she", "her", "hers", "it", "its", "they", "them", "their", "theirs", "what", "which",
		"who", "whom", "this", "that", "these", "those", "am", "is", "are", "was", "were", "be",
		"been", "being", "have", "has", "had", "having", "do", "does", "did", "doing", "would",
		"could", "ought", "as", "until", "because", "s", "t", "don", "let", "us", "also", "get",
		"got", "like", "yeah", "yes", "okay", "ok", "really", "know", "think", "going", "go",
		"one", "well", "much", "still", "back", "even", "want", "said", "say", "told", "tell",
	}
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}()
