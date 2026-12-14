package browser

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"manifold/internal/persistence/sqlite"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestChromePairing(t *testing.T) {
	t.Run("single site", func(t *testing.T) { testChromePairing(t, "https://shop.test", []string{"https://shop.test"}) })
	t.Run("delegated read", func(t *testing.T) { testChromePairing(t, ChromeWide, nil) })
}

func testChromePairing(t *testing.T, scope string, sites []string) {
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "pair.sqlite"), MaxOpenConns: 1})
	require.NoError(t, err)
	defer db.Close()
	rec := signalstest.New(t, nil)
	c := NewChrome(signals.WithRecorder(t.Context(), rec), db, sites, false)
	defer c.Close()
	token, err := c.Pair()
	require.NoError(t, err)
	port, secret, _ := strings.Cut(token, ".")
	key, err := base64.RawURLEncoding.DecodeString(secret)
	require.NoError(t, err)
	block, err := aes.NewCipher(key)
	require.NoError(t, err)
	aead, err := cipher.NewGCM(block)
	require.NoError(t, err)
	dial := func(origin string) (*websocket.Conn, *http.Response, error) {
		return websocket.DefaultDialer.Dial("ws://127.0.0.1:"+port+"/chrome", http.Header{"Origin": {origin}})
	}
	_, r, err := dial("https://shop.test")
	require.Error(t, err)
	require.Equal(t, 403, r.StatusCode)
	r.Body.Close()
	read := func(conn *websocket.Conn, seq string) chromePacket {
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
		_, frame, err := conn.ReadMessage()
		require.NoError(t, err)
		data, err := aead.Open(nil, frame[:12], frame[12:], []byte("manifold:1:host:"+seq))
		require.NoError(t, err)
		var p chromePacket
		require.NoError(t, json.Unmarshal(data, &p))
		return p
	}
	var replay []byte
	for _, scenario := range []string{"tamper", "replay", "other-site", "valid"} {
		if scenario == "other-site" && len(sites) == 0 {
			continue
		}
		conn, _, err := dial(extensionOrigin)
		require.NoError(t, err)
		defer conn.Close()
		challenge := read(conn, "1")
		require.Equal(t, "challenge", challenge.Type)
		hello := chromePacket{ID: challenge.ID, Origin: scope, Type: "hello"}
		if scenario == "other-site" {
			hello.Origin = "https://other.test"
		}
		data, _ := json.Marshal(hello)
		iv := make([]byte, 12)
		rand.Read(iv)
		frame := aead.Seal(iv, iv, data, []byte("manifold:1:extension:1"))
		switch scenario {
		case "tamper":
			replay = append([]byte(nil), frame...)
			frame[15] ^= 1
		case "replay":
			frame = replay
		}
		require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, frame))
		if scenario == "other-site" {
			result := read(conn, "2")
			require.Equal(t, "rejected", result.Type)
			require.Equal(t, "site", result.Status)
			require.Equal(t, "site", c.Status().Issue)
		}
		if scenario == "valid" {
			require.Equal(t, "paired", read(conn, "2").Type)
			require.True(t, c.Status().Connected)
			require.Empty(t, c.Status().Issue)
			require.False(t, c.Status().Pending)
			// The host records the pairing once the peer has its answer. Wait,
			// because this peer grants a site faster than a person could.
			require.Eventually(t, func() bool { return len(signalstest.Of[signals.BrowserEnded](rec)) == 1 }, 3*time.Second, time.Millisecond)
			// Drive a real paired read against this synthetic peer, then offer
			// its opaque receipt to the wrong turn and to its owner twice.
			chat := c.Chat()
			require.NoError(t, chat.Arm(0, "paired", "project", hello.Origin))
			ctx, finish := StartTurn(t.Context(), 0, "paired", "project", "orchestrator")
			defer finish()
			c.BindTurn(ctx)
			child, stop := StartTurn(ForSpecialist(ctx), 0, "paired", "project", "delegated")
			defer stop()
			if scope == ChromeWide {
				require.True(t, InheritedChrome(child))
				ctx = child
			} else {
				_, err = chat.Call(WithCall(child, "denied"), []byte(`{"action":"chrome_observe"}`))
				require.ErrorIs(t, err, Denied)
			}
			type reply struct {
				receipt any
				err     error
			}
			done := make(chan reply, 1)
			go func() {
				v, e := chat.Call(WithCall(ctx, "first"), []byte(`{"action":"chrome_observe"}`))
				done <- reply{v, e}
			}()
			command := read(conn, "3")
			require.Equal(t, "execute", command.Type)
			require.NotNil(t, command.Command)
			require.Equal(t, "observe", command.Command.Action)
			require.NotEmpty(t, command.Lease)
			answer, err := json.Marshal(chromePacket{ID: command.ID, Type: "result", Origin: "https://shop.test", Status: "ok", Text: "private fixture text", Document: "doc"})
			require.NoError(t, err)
			nonce := make([]byte, 12)
			rand.Read(nonce)
			require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, aead.Seal(nonce, nonce, answer, []byte("manifold:1:extension:2"))))
			var result reply
			select {
			case result = <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("paired read timed out")
			}
			require.NoError(t, result.err)
			receipt, err := json.Marshal(result.receipt)
			require.NoError(t, err)
			require.NotContains(t, string(receipt), "private fixture text")
			other, end := StartTurn(t.Context(), 0, "other", "project", "orchestrator")
			defer end()
			for _, test := range []struct {
				turn context.Context
				want string
			}{{other, "stale_browser_binding"}, {ctx, "private fixture text"}, {ctx, "stale_browser_binding"}} {
				text, image := TakeResult(test.turn, receipt)
				require.Contains(t, string(text), test.want)
				require.Empty(t, image)
			}
			prefs, err := c.Preferences(t.Context(), 0)
			require.NoError(t, err)
			prefs.TextOnly = true
			require.NoError(t, c.Update(t.Context(), 0, prefs))
			require.Empty(t, chat.Status(0, "paired", "project").Origin)
			require.ErrorIs(t, c.Update(t.Context(), 0, prefs), Stale)
			release := read(conn, "4")
			require.Equal(t, "release", release.Type)
			require.Equal(t, command.Lease, release.Lease)
			require.True(t, release.KeepTab)
			// End the binding first, then release the chat's ownership of the tab.
			stopGrant := read(conn, "5")
			require.Equal(t, "release", stopGrant.Type)
			require.Equal(t, release.Lease, stopGrant.Lease)
			require.False(t, stopGrant.KeepTab)
			require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, frame))
		}
		_, _, err = conn.ReadMessage()
		require.Error(t, err)
		require.Eventually(t, func() bool { return !c.Status().Connected }, time.Second, time.Millisecond)
	}
	c.Close()
	events := signalstest.Of[signals.BrowserEnded](rec)
	require.Len(t, events, 4)
	require.Equal(t, signals.BrowserPair, events[0].Action)
	require.Equal(t, signals.OutcomeSuccess, events[0].Outcome)
	require.Equal(t, signals.BrowserGrant, events[1].Action)
	require.Equal(t, signals.BrowserStop, events[2].Action)
	require.Equal(t, signals.BrowserDisconnect, events[3].Action)
	_, err = c.Pair()
	require.ErrorIs(t, err, Denied)
}

func TestChromeWaitPolling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cmd := Command{Action: "wait", Tab: "t2", Document: "original", Values: []string{"target"}}
		for _, hit := range []bool{false, true} {
			doc := cmd.Document
			calls := 0
			r, matched, err := waitChromeText(t.Context(), cmd, func(c Command) (chromePacket, error) {
				require.Equal(t, Command{Action: "observe", Document: doc, Tab: "t2"}, c)
				calls++
				doc = rand.Text()
				text := "loading"
				if hit && calls == 2 {
					text = "target"
				}
				return chromePacket{Text: text, Document: doc}, nil
			})
			require.NoError(t, err)
			require.Equal(t, hit, *matched)
			require.Equal(t, doc, r.Document)
			if hit {
				require.Equal(t, 2, calls)
			} else {
				require.Equal(t, 5, calls)
				require.Equal(t, "loading", r.Text)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		_, matched, err := waitChromeText(ctx, cmd, func(Command) (chromePacket, error) { return chromePacket{Document: "next"}, nil })
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Nil(t, matched)
		_, _, err = waitChromeText(t.Context(), cmd, func(Command) (chromePacket, error) { return chromePacket{}, Stale })
		require.ErrorIs(t, err, Stale)
	})
}

func TestReadDeadlineKeepsBinding(t *testing.T) {
	l := fixture(t)
	l.f.entered = make(chan struct{}, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err := l.svc.Run(ctx, l.b, "slow", read)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Len(t, l.f.entered, 1)
	l.f.entered = nil
	_, err = l.run("next", read)
	require.NoError(t, err)
}

// Model three simultaneous tab waits. The service serializes them on the
// binding, but each dispatch must get a fresh execution deadline.
type deadlineProbe struct {
	Driver
	deadlines chan time.Time
	proceed   chan struct{}
}

func (p *deadlineProbe) Execute(ctx context.Context, _ Binding, _ Command, _ string) (Output, error) {
	deadline, _ := ctx.Deadline()
	p.deadlines <- deadline
	select {
	case <-p.proceed:
		return Output{}, nil
	case <-ctx.Done():
		return Output{}, ctx.Err()
	}
}

func TestChromeBatchWaitDeadlines(t *testing.T) {
	l := fixture(t)
	probe := &deadlineProbe{Driver: l.f, deadlines: make(chan time.Time, 3), proceed: make(chan struct{}, 3)}
	l.svc.driver = probe
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lease, err := l.svc.get(l.b)
	require.NoError(t, err)
	results := make(chan error, 3)
	for _, tab := range []string{"t1", "t2", "t3"} {
		go func() {
			_, err := l.svc.Run(ctx, l.b, tab, Command{Action: "wait", Tab: tab, Values: []string{"absent"}})
			results <- err
		}()
	}
	require.Eventually(t, func() bool { return len(lease.waiting) == 3 }, time.Second, time.Millisecond)
	var previous time.Time
	for range 3 {
		select {
		case deadline := <-probe.deadlines:
			require.True(t, deadline.After(previous))
			// A queued operation should get 30 seconds starting after this release.
			previous = time.Now().Add(30 * time.Second)
			probe.proceed <- struct{}{}
		case <-time.After(time.Second):
			t.Fatal("missing dispatch")
		}
	}
	for range 3 {
		require.NoError(t, <-results)
	}
}

func TestChromeWideOrigins(t *testing.T) {
	for _, raw := range []string{"https://localhost/", "https://127.0.0.1", "https://[::1]", "https://foo.local", "https://intranet", "https://user@shop.test", "http://shop.test", "https://site.com:8080", "https://shop..test", "https://*"} {
		require.False(t, chromeSiteAllowed(ChromeWide, origin(raw)), raw)
	}
	require.True(t, chromeSiteAllowed(ChromeWide, "https://news.test"))
	require.False(t, chromeSiteAllowed("https://shop.test", "https://news.test"))
}

func TestChromeCloseDuringPairing(t *testing.T) {
	t.Parallel()
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "pair.sqlite")})
	require.NoError(t, err)
	defer db.Close()
	rec := signalstest.New(t, nil)
	broker := NewChrome(signals.WithRecorder(t.Context(), rec), db, nil, false)
	defer broker.Close()
	token, err := broker.Pair()
	require.NoError(t, err)
	port, _, _ := strings.Cut(token, ".")
	conn, _, err := websocket.DefaultDialer.Dial("ws://127.0.0.1:"+port+"/chrome", http.Header{"Origin": {extensionOrigin}})
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(time.Second)))
	_, _, err = conn.ReadMessage()
	require.NoError(t, err)
	broker.Close()
	events := signalstest.Of[signals.BrowserEnded](rec)
	require.Len(t, events, 1)
	require.Equal(t, signals.OutcomeCancelled, events[0].Outcome)
	require.False(t, broker.Status().Pending)
	_, _, err = conn.ReadMessage()
	require.Error(t, err)
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) {
		require.False(t, timeout.Timeout(), "pending connection survived shutdown")
	}
	_, err = broker.Pair()
	require.ErrorIs(t, err, Denied)
}

func TestChromeScopeRequiresExplicitSpecialistHandoff(t *testing.T) {
	t.Parallel()
	for _, origin := range []string{ChromeWide, "https://shop.test"} {
		t.Run(origin, func(t *testing.T) {
			k := session{7, "A"}
			grant := &permission{origin: origin, project: "project"}
			link := &chromeLink{site: origin, done: make(chan struct{})}
			link.chat = &Chat{svc: &Service{driver: link}, active: map[session]*permission{k: grant}}
			c := &Chrome{link: link}
			parent, end := StartTurn(t.Context(), 7, "A", "project", "orchestrator")
			defer end()
			c.BindTurn(parent)
			check := func(ctx context.Context, user int64, chat, project string, want bool) context.Context {
				t.Helper()
				child, stop := StartTurn(ctx, user, chat, project, "delegated")
				t.Cleanup(stop)
				require.Equal(t, want, InheritedChrome(child))
				return child
			}
			check(parent, 7, "A", "project", false)
			check(ForSpecialist(parent), 7, "B", "project", false)
			check(ForSpecialist(parent), 8, "A", "project", false)
			check(ForSpecialist(parent), 7, "A", "other", false)
			offered := ForSpecialist(parent)
			child := check(offered, 7, "A", "project", origin == ChromeWide)
			check(offered, 7, "A", "project", false)
			check(ForSpecialist(child), 7, "A", "project", false)
			// A child may never edit, even if the parent has draft privileges.
			_, err := link.chat.claim(child, child.Value(runKey{}).(*turn), Command{Action: "fill"})
			require.ErrorIs(t, err, Denied)
			other, closeOther := StartTurn(t.Context(), 7, "A", "project", "orchestrator")
			defer closeOther()
			c.BindTurn(other)
			check(ForSpecialist(other), 7, "A", "project", false)
			late := ForSpecialist(parent)
			link.chat.Stop(7, "A")
			require.False(t, InheritedChrome(child))
			check(late, 7, "A", "project", false)
			end()
			check(ForSpecialist(parent), 7, "A", "project", false)
		})
	}
}

func TestSuspendInvalidatesPairing(t *testing.T) {
	t.Parallel()
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "pair.sqlite")})
	require.NoError(t, err)
	defer db.Close()
	c := NewChrome(t.Context(), db, nil, false)
	defer c.Close()
	old, err := c.Pair()
	require.NoError(t, err)
	c.SetSleeping(true)
	require.False(t, c.Status().Pending)
	_, err = c.Pair()
	require.ErrorIs(t, err, Denied)
	c.SetSleeping(false)
	next, err := c.Pair()
	require.NoError(t, err)
	require.NotEqual(t, old, next)
	c.Close()
	c.SetSleeping(false)
	_, err = c.Pair()
	require.ErrorIs(t, err, Denied)
}
