package signals

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestUsageKind(t *testing.T) {
	t.Parallel()

	assert.Equal(t, UsageUnavailable, Usage{}.Kind(), "the zero usage is missing, not zero tokens")
	assert.Equal(t, UsageUnavailable, Usage{State: UsageUnavailable}.Kind())
	assert.Equal(t, UsageMeasured, Usage{State: UsageMeasured}.Kind())
	assert.Equal(t, UsageEstimated, Usage{State: UsageEstimated}.Kind())
}

func TestCleanModel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "model-a.1", "model-a.1"},
		{"namespaced", "accounts/acme/models/large@2026", "accounts/acme/models/large@2026"},
		{"tag", "family:8b-q4", "family:8b-q4"},
		{"trimmed", "  model-a\n", "model-a"},
		{"unix path", "/Users/someone/models/tiny.gguf", "tiny.gguf"},
		{"home path", "~/models/tiny.gguf", "tiny.gguf"},
		{"relative path", "./models/tiny.gguf", "tiny.gguf"},
		{"windows path", `C:\Users\someone\models\tiny.gguf`, "tiny.gguf"},
		{"windows forward path", "C:/Users/someone/tiny.gguf", "tiny.gguf"},
		{"spaces", "My Model (Q4)", "My_Model__Q4_"},
		{"line break inside", "a\nb", "a_b"},
		{"punctuation", "m?x=1&y", "m_x_1_y"},
		{"not ASCII", "modèle", "mod__le"},
		{"malformed UTF-8", "m\xff\xfe", "m__"},
		{"empty", "", ""},
		{"too long", strings.Repeat("a", 300), strings.Repeat("a", maxModelLen)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := CleanModel(test.in)
			assert.Equal(t, test.want, got)
			assert.Equal(t, got, CleanModel(got), "cleaning is stable")
			assert.True(t, utf8.ValidString(got))
			assert.LessOrEqual(t, len(got), maxModelLen)
		})
	}
}

func TestCleanModelDropsURLs(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"https://api.invalid/model", "https://user:secret@api.invalid/model?token=fixture", "//user:secret@host.invalid/model", "file:///private/fixture"} {
		assert.Empty(t, CleanModel(raw))
	}
}

func TestCompositionTravelsInContext(t *testing.T) {
	t.Parallel()

	assert.Equal(t, Composition{}, CompositionFrom(t.Context()), "no estimate is missing, not zero")
	want := Composition{Estimated: true, ToolSchemas: 900, Images: 85}
	ctx := WithComposition(t.Context(), want)
	assert.Equal(t, want, CompositionFrom(ctx))
	assert.Equal(t, Composition{Estimated: true}, CompositionFrom(WithComposition(ctx, Composition{Estimated: true})), "the latest request replaces the estimate")
}
