package databases

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLitePlaceholderIndices(t *testing.T) {
	t.Parallel()
	require.Equal(t, "SELECT ?3, ?1, ?2, ?3, ?10, '$'", sqliteQuestionPlaceholders("SELECT $3, $1, $2, $3, $10, '$'"))
}
