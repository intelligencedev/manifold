package chromium

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"manifold/internal/browser"

	"github.com/stretchr/testify/require"
)

func TestBindingLifetime(t *testing.T) {
	t.Parallel()
	b := browser.Binding{ID: "one", Origin: "https://fixture.invalid", Write: true}
	var closed atomic.Int32
	view := &tab{
		ctx: t.Context(), site: b.Origin, document: "page", fieldDoc: "page",
		fields:  map[string]draftField{"f": {Label: "City", Kind: "fill"}},
		receipt: editReceipt{Document: "before", Operation: "op"},
		close:   func() { closed.Add(1) },
	}
	driver := &Driver{tabs: map[string]*tab{b.ID: view}}
	fill := browser.Command{Action: "fill", Document: "page", Ref: "f", Values: []string{"example"}}
	label, err := driver.Describe(b, fill)
	require.NoError(t, err)
	require.Equal(t, "City", label)
	readonly := b
	readonly.Write = false
	_, err = driver.Describe(readonly, fill)
	require.ErrorIs(t, err, browser.Denied)
	over := fill
	over.Values = []string{strings.Repeat("x", 257)}
	_, err = driver.Describe(b, over)
	require.ErrorIs(t, err, browser.Denied)
	_, err = driver.Verify(t.Context(), b, "op")
	require.ErrorIs(t, err, browser.Stale)
	_, err = driver.Verify(t.Context(), readonly, "op")
	require.ErrorIs(t, err, browser.Unknown)
	driver.newDocument(view)
	require.NotEqual(t, "page", view.document)
	_, err = driver.Describe(b, fill)
	require.ErrorIs(t, err, browser.Denied)
	_, err = driver.Verify(t.Context(), b, "op")
	require.ErrorIs(t, err, browser.Unknown)
	_, err = driver.Execute(t.Context(), b, fill, "edit")
	require.ErrorIs(t, err, browser.Stale)
	var releases sync.WaitGroup
	for range 10 {
		releases.Go(func() { driver.Release(b.ID) })
	}
	releases.Wait()
	require.EqualValues(t, 1, closed.Load())
	_, err = driver.Execute(t.Context(), b, browser.Command{Action: "observe"}, "observe")
	require.ErrorIs(t, err, browser.Stale)
}

func TestCancelledDriverCalls(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b := browser.Binding{ID: "fixture", Origin: "https://fixture.invalid", Write: true}
	driver := &Driver{tabs: map[string]*tab{b.ID: {ctx: t.Context(), site: b.Origin}}}
	_, err := driver.Execute(ctx, b, browser.Command{Action: "wait"}, "call")
	require.ErrorIs(t, err, context.Canceled)
	ok, err := driver.Verify(ctx, b, "operation")
	require.False(t, ok)
	require.ErrorIs(t, err, context.Canceled)
}
