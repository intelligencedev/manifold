package durableapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/durable"
)

func FuzzEventListFilter(f *testing.F) {
	f.Add("", "", "")
	f.Add("5", "0", "0")
	f.Add("999999", " 12", "")
	f.Add("-1", "", "7")
	f.Add("1", "", "9223372036854775808")
	f.Add("1", "", "9223372036854775807")
	f.Fuzz(func(t *testing.T, limit, after, before string) {
		query := url.Values{"limit": {limit}, "after": {after}, "before": {before}}
		filter, err := eventListFilterFromQuery(query)
		if err != nil {
			require.Zero(t, filter, "a rejected query must not leave a usable partial filter")
			return
		}
		if strings.TrimSpace(after) != "" && strings.TrimSpace(before) != "" {
			t.Fatal("accepted both cursor directions")
		}
		require.Positive(t, filter.Limit)
		require.LessOrEqual(t, filter.Limit, durable.MaxEventListLimit)
		require.GreaterOrEqual(t, filter.AfterSequence, int64(0))
		require.GreaterOrEqual(t, filter.BeforeSequence, int64(0))

		// Reissuing the normalized page must not change its direction or bounds.
		canonical := url.Values{"limit": {strconv.Itoa(filter.Limit)}}
		if filter.AfterSequence > 0 {
			canonical.Set("after", strconv.FormatInt(filter.AfterSequence, 10))
		}
		if filter.BeforeSequence > 0 {
			canonical.Set("before", strconv.FormatInt(filter.BeforeSequence, 10))
		}
		again, err := eventListFilterFromQuery(canonical)
		require.NoError(t, err)
		require.Equal(t, filter, again)
	})
}

// Exercise the complete HTTP page including the in-memory history scan,
// event cloning and JSON encoding. Keep the response size fixed as history grows.
func BenchmarkEventPage(b *testing.B) {
	for _, size := range []int{100, 1000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			h := newHarness(b)
			id := h.spawn(b, owner)
			for i := range size {
				_, err := h.store.AppendTaskEvent(b.Context(), id, "progress", map[string]any{"step": i})
				require.NoError(b, err)
			}
			handler := TaskDetailHandler(h.deps)
			path := "/api/durable/tasks/" + id + "/events?after=25&limit=25"
			response := serve(handler, http.MethodGet, path, "")
			require.Equal(b, http.StatusOK, response.Code)
			var page struct{ Events []durable.Event }
			require.NoError(b, json.Unmarshal(response.Body.Bytes(), &page))
			require.Len(b, page.Events, 25)
			require.Equal(b, int64(26), page.Events[0].Sequence)
			b.ReportAllocs()
			for b.Loop() {
				if got := serve(handler, http.MethodGet, path, ""); got.Code != http.StatusOK {
					b.Fatalf("page returned %d", got.Code)
				}
			}
		})
	}
}
