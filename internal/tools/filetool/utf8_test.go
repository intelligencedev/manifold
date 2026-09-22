package filetool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/sandbox"
)

func TestAlignUTF8Window(t *testing.T) {
	t.Parallel()

	euro := "€" // 3 bytes: e2 82 ac
	tests := []struct {
		name        string
		data        []byte
		moreFollows bool
		wantLead    int
		want        []byte
	}{
		{name: "aligned ascii", data: []byte("abc"), moreFollows: true, want: []byte("abc")},
		{name: "split rune at end", data: []byte("ab" + euro[:2]), moreFollows: true, want: []byte("ab")},
		{name: "split rune at end of file kept", data: []byte("ab" + euro[:2]), moreFollows: false, want: []byte("ab" + euro[:2])},
		{name: "offset inside rune", data: []byte(euro[1:] + "ab"), moreFollows: false, wantLead: 2, want: []byte("ab")},
		{name: "split both ends", data: []byte(euro[2:] + "x" + euro[:1]), moreFollows: true, wantLead: 1, want: []byte("x")},
		{name: "complete rune at end", data: []byte("a" + euro), moreFollows: true, want: []byte("a" + euro)},
		{name: "binary left alone", data: []byte{0x80, 0x00, 0xff, 0xe2}, moreFollows: true, want: []byte{0x80, 0x00, 0xff, 0xe2}},
		{name: "window of only a partial rune", data: []byte(euro[:2]), moreFollows: true, want: []byte(euro[:2])},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			lead, got := alignUTF8Window(tt.data, tt.moreFollows)
			assert.Equal(t, tt.wantLead, lead)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestReadToolPagesMultibyteTextWithoutBase64(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	base := filepath.Join(tmp, "project")
	require.NoError(t, os.MkdirAll(base, 0o755))
	original := strings.Repeat("héllo wörld — 日本語 ✓\n", 50)
	require.NoError(t, os.WriteFile(filepath.Join(base, "multi.txt"), []byte(original), 0o644))

	tool := NewReadTool([]string{tmp}, 0)
	ctx := sandbox.WithBaseDir(context.Background(), base)

	// Page sizes chosen so boundaries land inside multibyte runes.
	for _, pageSize := range []int{7, 13, 100} {
		var b strings.Builder
		var offset int64
		for pages := 0; ; pages++ {
			require.Less(t, pages, len(original), "pagination did not advance")
			raw := fmt.Sprintf(`{"path":"multi.txt","offset_bytes":%d,"max_bytes":%d}`, offset, pageSize)
			respAny, err := tool.Call(ctx, json.RawMessage(raw))
			require.NoError(t, err)
			resp := respAny.(readResult)
			require.True(t, resp.OK, resp.Error)
			require.Equal(t, "utf-8", resp.Encoding, "page at offset %d (size %d) fell back to %s", offset, pageSize, resp.Encoding)
			require.Equal(t, offset, resp.Offset)
			b.WriteString(resp.Content)
			if !resp.Truncated {
				break
			}
			require.Greater(t, resp.NextOffset, offset)
			offset = resp.NextOffset
		}
		assert.Equal(t, original, b.String(), "page size %d", pageSize)
	}
}
