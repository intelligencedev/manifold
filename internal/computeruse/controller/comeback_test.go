package controller

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestComeBack(t *testing.T) {
	for _, c := range []struct {
		name           string
		chat           string
		front, busy    bool
		typing         int32 // How many looks find the user typing.
		startsMeantime bool
		want           []string
	}{
		{name: "another app is in front", chat: "chat", want: []string{"chat"}},
		{name: "waits for a pause in typing", chat: "chat", typing: 2, want: []string{"chat"}},
		{name: "already in Manifold", chat: "chat", front: true},
		{name: "another task runs", chat: "chat", busy: true},
		{name: "another task starts while waiting", chat: "chat", typing: 2, startsMeantime: true},
		{name: "no chat"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := testDesktop(t, filepath.Join(t.TempDir(), "test.db"))
			d.ComeBack("chat") // Nothing is set up yet, so nothing happens.
			var shown []string
			var looks atomic.Int32
			d.OnComeBack(func(chat string) { shown = append(shown, chat) })
			d.back.front = func() bool { return c.front }
			begin := func() {
				d.mu.Lock()
				defer d.mu.Unlock()
				d.current = &operation{ctx: t.Context(), cancel: func() {}}
			}
			d.back.typing = func() bool {
				n := looks.Add(1)
				if n == 2 && c.startsMeantime {
					begin()
				}
				return n <= c.typing
			}
			if c.busy {
				begin()
			}
			d.ComeBack(c.chat)
			d.wg.Wait()
			require.Equal(t, c.want, shown)
			d.mu.Lock()
			d.current = nil
			d.mu.Unlock()
		})
	}
}
