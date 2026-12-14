package textsplitters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMarkdownSplitter(t *testing.T) {
	t.Parallel()
	const text = "Preamble.\n\n# One\n\nFirst.\n\n## Detail\n\nMore.\n\n# Two\n\nSecond."
	tests := []struct {
		name    string
		headers []string
		want    []string
	}{
		{
			name: "every heading by default",
			want: []string{"Preamble.", "# One", "First.", "## Detail", "More.", "# Two", "Second."},
		},
		{
			name:    "only the chosen levels",
			headers: []string{"#"},
			want:    []string{"Preamble.", "# One", "First.\n## Detail\nMore.", "# Two", "Second."},
		},
		{
			name:    "no heading at the chosen level",
			headers: []string{"###"},
			want:    []string{"Preamble.\n# One\nFirst.\n## Detail\nMore.\n# Two\nSecond."},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			splitter, err := NewFromConfig(Config{Kind: KindMarkdown, Markdown: MarkdownConfig{
				Headers: test.headers,
				Within:  BoundaryConfig{Unit: UnitChars, Size: 200},
			}})
			require.NoError(t, err)
			assert.Equal(t, test.want, splitter.Split(text))
		})
	}
}
