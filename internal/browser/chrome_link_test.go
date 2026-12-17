package browser

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChromeLinkDescribeUsesCurrentObservation(t *testing.T) {
	t.Parallel()
	b := Binding{ID: "bind", Origin: "https://shop.test"}
	l := &chromeLink{fields: map[string]chromePacket{
		"bind" + "tab": {Document: "doc-1", Fields: map[string]string{
			"r1": "City",
			"r2": strings.Repeat("x", 181),
			"r3": "Line\nbreak",
			"r4": "",
		}},
	}}
	tests := []struct {
		name string
		cmd  Command
		want string
		err  error
	}{
		{"current label", Command{Tab: "tab", Document: "doc-1", Ref: "r1"}, "City", nil},
		{"older observation", Command{Tab: "tab", Document: "doc-0", Ref: "r1"}, "", Stale},
		{"other tab", Command{Tab: "other", Document: "doc-1", Ref: "r1"}, "", Stale},
		{"unknown ref", Command{Tab: "tab", Document: "doc-1", Ref: "missing"}, "", Stale},
		{"oversized label", Command{Tab: "tab", Document: "doc-1", Ref: "r2"}, "", Stale},
		{"multi-line label", Command{Tab: "tab", Document: "doc-1", Ref: "r3"}, "", Stale},
		{"empty label", Command{Tab: "tab", Document: "doc-1", Ref: "r4"}, "", Stale},
	}
	for _, tc := range tests {
		got, err := l.Describe(b, tc.cmd)
		assert.Equal(t, tc.want, got, tc.name)
		assert.ErrorIs(t, err, tc.err, tc.name)
	}
}

// chromePeer is the extension side of an encrypted link, driven by the test.
type chromePeer struct {
	conn *websocket.Conn
	aead cipher.AEAD
}

func newChromeLinkPair(t *testing.T) (*chromeLink, *chromePeer) {
	t.Helper()
	block, err := aes.NewCipher(make([]byte, 32))
	require.NoError(t, err)
	aead, err := cipher.NewGCM(block)
	require.NoError(t, err)
	accepted := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err == nil {
			accepted <- c
		}
	}))
	t.Cleanup(srv.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	require.NoError(t, err)
	server := <-accepted
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	l := &chromeLink{
		conn: server, cipher: aead, site: "https://shop.test", done: make(chan struct{}),
		pending: map[string]chan chromePacket{}, grants: map[string]string{"bind": "lease-1"},
	}
	return l, &chromePeer{conn: client, aead: aead}
}

// answer reads one host packet and delivers a reply as the link's reader
// would. It runs off the test goroutine, so it reports with assert only.
func (p *chromePeer) answer(t *testing.T, l *chromeLink, reply chromePacket) chromePacket {
	var sent chromePacket
	_, frame, err := p.conn.ReadMessage()
	if !assert.NoError(t, err) || !assert.Greater(t, len(frame), 12) {
		return sent
	}
	data, err := p.aead.Open(nil, frame[:12], frame[12:], []byte("manifold:1:host:1"))
	if !assert.NoError(t, err) || !assert.NoError(t, json.Unmarshal(data, &sent)) {
		return sent
	}
	l.mu.Lock()
	ch := l.pending[sent.ID]
	l.mu.Unlock()
	if assert.NotNil(t, ch) {
		reply.ID = sent.ID
		ch <- reply
	}
	return sent
}

func TestChromeLinkVerify(t *testing.T) {
	t.Parallel()
	b := Binding{ID: "bind", Origin: "https://shop.test"}
	for _, verified := range []bool{true, false} {
		l, peer := newChromeLinkPair(t)
		done := make(chan struct{})
		var sent chromePacket
		go func() {
			defer close(done)
			sent = peer.answer(t, l, chromePacket{Status: "ok", Origin: "https://shop.test", Verified: verified})
		}()
		ok, err := l.Verify(t.Context(), b, "operation-7")
		<-done
		require.NoError(t, err)
		assert.Equal(t, verified, ok)
		assert.Equal(t, "verify", sent.Type)
		assert.Equal(t, "operation-7", sent.Operation)
		assert.Equal(t, "lease-1", sent.Lease)
	}

	l, peer := newChromeLinkPair(t)
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		peer.answer(t, l, chromePacket{Status: "ok", Origin: "https://elsewhere.test", Verified: true})
	}()
	ok, err := l.Verify(t.Context(), b, "operation-8")
	<-answered
	assert.False(t, ok, "a reply from another site is not proof")
	assert.ErrorIs(t, err, Denied)
}

func TestChromeLinkVerifyRefusesWithoutAuthority(t *testing.T) {
	t.Parallel()
	l := &chromeLink{site: "https://shop.test", grants: map[string]string{"bind": "lease"}, pending: map[string]chan chromePacket{}, done: make(chan struct{})}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		name string
		ctx  context.Context
		b    Binding
	}{
		{"other site", t.Context(), Binding{ID: "bind", Origin: "https://other.test"}},
		{"released grant", t.Context(), Binding{ID: "gone", Origin: "https://shop.test"}},
		{"canceled", canceled, Binding{ID: "bind", Origin: "https://shop.test"}},
	}
	for _, tc := range tests {
		ok, err := l.Verify(tc.ctx, tc.b, "op")
		assert.False(t, ok, tc.name)
		assert.ErrorIs(t, err, Denied, tc.name)
	}
}

func TestBindSpecialistTurnOnlyForDirectSpecialists(t *testing.T) {
	t.Parallel()
	tests := []struct {
		agent string
		bind  bool
	}{
		{"researcher", true},
		{"orchestrator", false},
		{"delegated", false},
		{"", false},
	}
	for _, tc := range tests {
		t.Run(tc.agent, func(t *testing.T) {
			t.Parallel()
			k := session{7, "A"}
			grant := &permission{origin: "https://shop.test", project: "project"}
			link := &chromeLink{site: grant.origin, done: make(chan struct{})}
			link.chat = &Chat{svc: &Service{driver: link}, active: map[session]*permission{k: grant}}
			c := &Chrome{link: link}

			ctx, end := StartTurn(t.Context(), 7, "A", "project", tc.agent)
			c.BindSpecialistTurn(ctx)
			tr := ctx.Value(runKey{}).(*turn)
			if !tc.bind {
				assert.Empty(t, grant.run)
				assert.False(t, tr.directChrome)
				end()
				return
			}
			assert.Equal(t, tr.scope.Run, grant.run)
			assert.True(t, tr.directChrome)

			// A second direct turn cannot take a grant that is in use.
			other, endOther := StartTurn(t.Context(), 7, "A", "project", tc.agent)
			c.BindSpecialistTurn(other)
			assert.False(t, other.Value(runKey{}).(*turn).directChrome)
			endOther()

			end()
			assert.Empty(t, grant.run, "ending the turn releases the binding")
		})
	}

	// A specialist in another project never binds the chat's grant.
	k := session{7, "A"}
	grant := &permission{origin: "https://shop.test", project: "project"}
	link := &chromeLink{site: grant.origin, done: make(chan struct{})}
	link.chat = &Chat{svc: &Service{driver: link}, active: map[session]*permission{k: grant}}
	ctx, end := StartTurn(t.Context(), 7, "A", "elsewhere", "researcher")
	defer end()
	(&Chrome{link: link}).BindSpecialistTurn(ctx)
	assert.Empty(t, grant.run)
}
