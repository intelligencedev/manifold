package signals

import (
	"context"
	"strings"
)

// Usage is the token usage of one provider attempt.
//
// Input and Output are the totals the provider bills. Cached and Reasoning
// are parts of those totals, kept as annotations: Cached is already inside
// Input and Reasoning is already inside Output. A provider adapter that
// receives them as separate numbers adds them into the totals before it
// reports. Nothing downstream adds an annotation to a total.
//
// The zero Usage means the provider reported nothing. That is "unavailable",
// which is shown apart from zero.
type Usage struct {
	State     UsageState
	Input     int64
	Output    int64
	Cached    int64
	Reasoning int64
}

// Kind returns the state of u, reading the zero value as unavailable.
func (u Usage) Kind() UsageState {
	if u.State == "" {
		return UsageUnavailable
	}
	return u.State
}

// Composition is the estimated make-up of one provider request, in tokens.
// The categories are the ones the chat stream reports as
// request_token_estimates. They are estimates made before the request is
// sent. They are never added to measured usage, SavedToolResults is never
// subtracted from a billed total, and no cost is derived from them.
//
// Estimated is false when the producer made no estimate. That is "missing",
// which is shown apart from zero.
type Composition struct {
	Estimated           bool
	Images              int64
	ToolSchemas         int64
	ToolArguments       int64
	FreshToolResults    int64
	ReplayedToolResults int64
	// SavedToolResults is the estimated number of tokens that compaction of
	// tool results kept out of the request.
	SavedToolResults int64
}

type compositionKey struct{}

// WithComposition returns ctx carrying the estimated make-up of the provider
// request about to be sent with it.
func WithComposition(ctx context.Context, c Composition) context.Context {
	return context.WithValue(ctx, compositionKey{}, c)
}

// CompositionFrom returns the estimate stored by WithComposition. Without
// one it returns the zero Composition, which means "missing".
func CompositionFrom(ctx context.Context) Composition {
	c, _ := ctx.Value(compositionKey{}).(Composition)
	return c
}

// maxModelLen bounds a model name.
const maxModelLen = 128

// CleanModel normalizes a configured model name and drops URLs. A local model is
// often configured as a file path; only its last element is kept. Characters
// outside ASCII letters, digits and "._:/@+-" become '_', and the result is
// cut to 128 bytes.
func CleanModel(name string) string {
	name = strings.TrimSpace(name)
	// Reject URLs before replacing punctuation. Scrubbing a delimiter does
	// nothing to protect credentials in the authority, path or query.
	if strings.Contains(name, "://") || strings.HasPrefix(name, "//") {
		return ""
	}
	if looksLikePath(name) {
		name = name[strings.LastIndexAny(name, `/\`)+1:]
	}
	if len(name) > maxModelLen {
		name = name[:maxModelLen]
	}
	clean := []byte(name)
	for i, c := range clean {
		if !isModelByte(c) {
			clean[i] = '_'
		}
	}
	return string(clean)
}

func looksLikePath(name string) bool {
	if strings.ContainsRune(name, '\\') || strings.HasPrefix(name, "/") ||
		strings.HasPrefix(name, "~") || strings.HasPrefix(name, ".") {
		return true
	}
	return len(name) > 2 && name[1] == ':' && name[2] == '/'
}

func isModelByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	return strings.IndexByte("._:/@+-", c) >= 0
}
