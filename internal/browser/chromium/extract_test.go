package chromium

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVirtualScroll(t *testing.T) {
	var r records
	var v pageRows
	v.Rows = []struct{ Key, Text string }{{"A", "A | -7 | kg"}, {"B", "B | 0 | pcs"}, {"A", "A | -7 | kg"}}
	first := r.extract("doc", v)
	require.Equal(t, 1, strings.Count(first, "-7 | kg"))
	require.Contains(t, first, "B | 0 | pcs")
	v.Rows = v.Rows[1:]
	v.Rows[0], v.Rows[1] = v.Rows[1], v.Rows[0]
	require.Contains(t, r.extract("doc", v), "recheck")
	v.Rows[0].Text = "A | 2 | kg"
	require.Contains(t, r.extract("doc", v), "A | 2 | kg")
	require.Contains(t, r.extract("next", v), "B | 0 | pcs")
}
