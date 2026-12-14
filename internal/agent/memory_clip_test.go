package agent

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestCapEvolvingMemoryPreservesWholeRunes(t *testing.T) {
	t.Parallel()
	source := "a" + strings.Repeat("☕", 10000)
	got := capEvolvingMemoryContext(source)
	require.True(t, utf8.ValidString(got))
	require.LessOrEqual(t, len(got), maxEvolvingMemoryContextChars)
}
