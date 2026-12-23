package controller

import (
	"os"
	"time"

	cu "manifold/internal/computeruse"
)

const (
	returnPoll = 100 * time.Millisecond
	// returnPatience is how long coming back waits for a pause in typing.
	returnPatience = 30 * time.Second
)

// comeback shows a chat again after an agent worked in another app.
type comeback struct {
	show   func(chat string)
	front  func() bool // Manifold is the app in front.
	typing func() bool // The user is typing, in any app.
}

// OnComeBack sets how a chat is brought to the front. Set it before use.
func (d *Desktop) OnComeBack(show func(chat string)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.back = comeback{
		show:   show,
		front:  func() bool { return cu.ForegroundPID() == os.Getpid() },
		typing: cu.RecentKeyboardInput,
	}
}

// ComeBack brings chat to the front once its agent is done with other apps, so
// the user sees the answer. It returns at once. It first waits for a pause in
// typing, or the keys would land in the message box. It does nothing when the
// user is in Manifold already, or when another task has begun.
func (d *Desktop) ComeBack(chat string) {
	d.mu.Lock()
	back := d.back
	if back.show == nil || chat == "" || d.closed {
		d.mu.Unlock()
		return
	}
	d.wg.Add(1)
	d.mu.Unlock()
	go func() {
		defer d.wg.Done()
		for start := time.Now(); back.typing() && time.Since(start) < returnPatience; {
			if d.busy() {
				return
			}
			time.Sleep(returnPoll)
		}
		if !d.busy() && !back.front() {
			back.show(chat)
		}
	}()
}

func (d *Desktop) busy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closed || d.current != nil
}
