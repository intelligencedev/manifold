package browser

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"manifold/internal/signals"
)

// Chrome owns one explicitly selected profile, window and origin at a time.
// No listening socket exists until a desktop user requests a pairing.
type Chrome struct {
	recorder signals.Recorder
	workers  sync.WaitGroup
	sockets  map[*websocket.Conn]struct{}
	mu       sync.Mutex
	db       *sql.DB
	sites    []string
	drafts   bool
	pending  net.Listener
	started  time.Time
	link     *chromeLink
	closed   bool
	sleeping bool
	issue    string
}

// ChromeWide is a permission scope, never a navigable URL.
const ChromeWide = "https://*"

// ValidChromeOrigin accepts one public HTTPS site using the same
// exclusions as the read-only research scope, or one exact loopback address.
// Wildcards are not sites.
func ValidChromeOrigin(site string) bool {
	return chromeLocalSite(site) || chromeSiteAllowed(ChromeWide, site)
}

func chromeSiteAllowed(scope, site string) bool {
	if scope != ChromeWide {
		return scope == site
	}
	if !siteName.MatchString(site) {
		return false
	}
	host := strings.TrimPrefix(site, "https://")
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	last := labels[len(labels)-1]
	switch last {
	case "localhost", "local", "internal", "lan", "home", "arpa", "corp", "onion":
		return false
	}
	return last[0] >= 'a' && last[0] <= 'z' && !strings.HasPrefix(last, "0x")
}

const extensionOrigin = "chrome-extension://nhkblffhcjkeehcjgcmojakgeofgjcoi"

// NewChrome creates an idle broker. An empty allowlist permits the user to choose
// a single HTTPS site or loopback address in the extension popup, never in a
// model tool call.
func NewChrome(ctx context.Context, db *sql.DB, sites []string, drafts bool) *Chrome {
	return &Chrome{recorder: signals.RecorderFrom(ctx), db: db, sites: append([]string(nil), sites...), drafts: drafts}
}

// ChromeStatus contains no tab IDs, cookies or pairing key.
type ChromeStatus struct {
	ExtensionVersion string `json:"extensionVersion,omitempty"`
	Issue            string `json:"issue,omitempty"`
	Connected        bool   `json:"connected"`
	Origin           string `json:"origin,omitempty"`
	Pending          bool   `json:"pending"`
	Drafts           bool   `json:"drafts"`
}

func (c *Chrome) Status() ChromeStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := ChromeStatus{Pending: c.pending != nil, Drafts: c.drafts, Issue: c.issue}
	if c.link != nil {
		st.Connected = true
		st.Origin = c.link.site
		st.ExtensionVersion = c.link.version
		st.Drafts = c.drafts && st.Origin != ChromeWide
	}
	return st
}
func (c *Chrome) current() *chromeLink {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.link
}

// Chat returns the active connection's permission manager.
func (c *Chrome) Chat() *Chat {
	if l := c.current(); l != nil {
		return l.chat
	}
	return nil
}

// SetSleeping closes invitations and the connected peer on suspend.
// Waking permits a fresh pairing, never reuse of an old peer.
func (c *Chrome) SetSleeping(sleeping bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.sleeping = sleeping
	c.mu.Unlock()
	if sleeping {
		c.Disconnect()
	}
}

// Disconnect cancels outstanding requests and invalidates every grant.
func (c *Chrome) Disconnect() {
	if c == nil {
		return
	}
	c.mu.Lock()
	l, ln := c.link, c.pending
	started := c.started
	c.link = nil
	c.issue = ""
	c.pending = nil
	// Upgraded connections are outside net/http's ownership even before
	// they authenticate. Disconnect must revoke those sockets too.
	sockets := c.sockets
	c.sockets = nil
	c.mu.Unlock()
	for conn := range sockets {
		conn.Close()
	}
	if ln != nil {
		ln.Close()
		c.record(signals.BrowserPair, started, context.Canceled)
	}
	if l != nil {
		l.shutdown()
		c.record(signals.BrowserDisconnect, time.Now(), nil)
	}
}
func (c *Chrome) Close() {
	if c != nil {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		c.Disconnect()
		c.workers.Wait()
	}
}

func (c *Chrome) record(action signals.BrowserAction, started time.Time, err error) {
	activity(signals.WithRecorder(context.Background(), c.recorder), signals.BrowserChrome, action, started, err)
}

// Pair returns a single-use, 60-second invitation for the toolbar popup.
func (c *Chrome) Pair() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.sleeping || c.db == nil || c.link != nil || c.pending != nil {
		return "", Denied
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", Unavailable
	}
	key := make([]byte, 32)
	rand.Read(key)
	c.pending = ln
	c.issue = ""
	started := time.Now()
	c.started = started
	server := &http.Server{ReadHeaderTimeout: 4 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096}
	capacity := make(chan struct{}, 4)
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case capacity <- struct{}{}:
			defer func() { <-capacity }()
		default:
			w.WriteHeader(429)
			return
		}
		if r.Host != ln.Addr().String() || r.URL.RequestURI() != "/chrome" || r.Method != "GET" || r.Header.Get("Origin") != extensionOrigin {
			w.WriteHeader(403)
			return
		}
		upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == extensionOrigin }}
		conn, e := upgrader.Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer conn.Close()
		c.mu.Lock()
		if c.closed || c.sleeping || c.pending != ln {
			c.mu.Unlock()
			return
		}
		if c.sockets == nil {
			c.sockets = make(map[*websocket.Conn]struct{})
		}
		c.sockets[conn] = struct{}{}
		c.workers.Add(1)
		c.mu.Unlock()
		defer c.workers.Done()
		defer func() { c.mu.Lock(); delete(c.sockets, conn); c.mu.Unlock() }()
		c.accept(ln, key, conn)
	})
	c.workers.Go(func() {
		timer := time.AfterFunc(time.Minute, func() { ln.Close() })
		_ = server.Serve(ln)
		_ = server.Close()
		timer.Stop()
		c.mu.Lock()
		expired := c.pending == ln
		if expired {
			c.pending = nil
			c.issue = "expired"
		}
		c.mu.Unlock()
		if expired {
			c.record(signals.BrowserPair, started, context.DeadlineExceeded)
		}
	})
	return fmt.Sprintf("%d.%s", ln.Addr().(*net.TCPAddr).Port, base64.RawURLEncoding.EncodeToString(key)), nil
}

type chromePacket struct {
	Version   string            `json:"version,omitempty"`
	Progress  *ChromeProgress   `json:"progress,omitempty"`
	Page      int               `json:"page,omitempty"`
	KeepTab   bool              `json:"keepTab,omitempty"`
	Type      string            `json:"type"`
	ID        string            `json:"id,omitempty"`
	Origin    string            `json:"origin,omitempty"`
	Group     string            `json:"group,omitempty"`
	Lease     string            `json:"lease,omitempty"`
	Operation string            `json:"operation,omitempty"`
	Command   *Command          `json:"command,omitempty"`
	Status    string            `json:"status,omitempty"`
	Text      string            `json:"text,omitempty"`
	Document  string            `json:"document,omitempty"`
	Fields    map[string]string `json:"fields,omitempty"`
	Partial   bool              `json:"partial,omitempty"`
	Verified  bool              `json:"verified,omitempty"`
}
type chromeLink struct {
	conn                *websocket.Conn
	cipher              cipher.AEAD
	sendMu              sync.Mutex
	sent, received      uint64
	mu                  sync.Mutex
	pending             map[string]chan chromePacket
	fields              map[string]chromePacket
	grants              map[string]string
	done                chan struct{}
	once                sync.Once
	site, salt, version string
	chat                *Chat
}

func (l *chromeLink) send(p chromePacket) error {
	data, e := json.Marshal(p)
	if e != nil || len(data) > 240<<10 {
		return Invalid
	}
	l.sendMu.Lock()
	defer l.sendMu.Unlock()
	l.sent++
	nonce := make([]byte, l.cipher.NonceSize())
	rand.Read(nonce)
	out := l.cipher.Seal(nonce, nonce, data, []byte("manifold:1:host:"+strconv.FormatUint(l.sent, 10)))
	_ = l.conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	return l.conn.WriteMessage(websocket.BinaryMessage, out)
}
func (l *chromeLink) read(timeout time.Duration) (p chromePacket, err error) {
	_ = l.conn.SetReadDeadline(time.Now().Add(timeout))
	kind, b, e := l.conn.ReadMessage()
	if e != nil || kind != websocket.BinaryMessage || len(b) < 28 {
		return p, Invalid
	}
	l.received++
	data, e := l.cipher.Open(nil, b[:12], b[12:], []byte("manifold:1:extension:"+strconv.FormatUint(l.received, 10)))
	if e != nil || json.Unmarshal(data, &p) != nil {
		return p, Denied
	}
	return p, nil
}

// Report only a fixed diagnostic code, never the invitation or handshake data.
func (c *Chrome) pairingIssue(ln net.Listener, issue string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == ln {
		c.issue = issue
	}
}
func (c *Chrome) accept(ln net.Listener, key []byte, conn *websocket.Conn) {
	conn.SetReadLimit(256 << 10)
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	l := &chromeLink{conn: conn, cipher: aead, salt: rand.Text(), pending: map[string]chan chromePacket{}, fields: map[string]chromePacket{}, grants: map[string]string{}, done: make(chan struct{})}
	challenge := rand.Text()
	if l.send(chromePacket{Type: "challenge", ID: challenge}) != nil {
		return
	}
	hello, err := l.read(5 * time.Second)
	if err != nil || hello.Type != "hello" || hello.ID != challenge {
		c.pairingIssue(ln, "key")
		return
	}
	allowed := len(c.sites) == 0
	for _, s := range c.sites {
		if s == hello.Origin {
			allowed = true
		}
	}
	reject := func(issue string) {
		c.pairingIssue(ln, issue)
		_ = l.send(chromePacket{Type: "rejected", Status: issue})
	}
	if !allowed || !(siteName.MatchString(hello.Origin) || chromeLocalSite(hello.Origin) || hello.Origin == ChromeWide && len(c.sites) == 0) {
		reject("site")
		return
	}
	l.site = hello.Origin
	if len(hello.Version) <= 24 && strings.Trim(hello.Version, "0123456789.") == "" {
		l.version = hello.Version
	}
	k := make([]byte, 32)
	rand.Read(k)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	svc, err := New(signals.WithRecorder(ctx, c.recorder), c.db, l, k)
	cancel()
	if err != nil {
		reject("storage")
		return
	}
	l.chat, err = NewManagedChat(svc, []string{l.site}, c.drafts && l.site != ChromeWide)
	if err != nil {
		reject("site")
		return
	}
	c.mu.Lock()
	if c.closed || c.sleeping || c.pending != ln || time.Since(c.started) >= time.Minute {
		c.mu.Unlock()
		reject("expired")
		return
	}
	started := c.started
	c.pending = nil
	c.link = l
	c.issue = ""
	c.mu.Unlock()
	ln.Close()

	defer func() {
		c.mu.Lock()
		remote := c.link == l
		if remote {
			c.link = nil
			c.issue = "disconnected"
		}
		c.mu.Unlock()
		l.shutdown()
		if remote {
			c.record(signals.BrowserDisconnect, time.Now(), Unavailable)
		}
	}()
	err = l.send(chromePacket{Type: "paired", Origin: l.site})
	c.record(signals.BrowserPair, started, err)
	if err != nil {
		return
	}
	for {
		p, e := l.read(50 * time.Second)
		if e != nil {
			return
		}
		if p.Type == "ping" {
			if l.send(chromePacket{Type: "pong"}) != nil {
				return
			}
			continue
		}
		if p.Type != "result" || p.ID == "" {
			return
		}
		l.mu.Lock()
		ch := l.pending[p.ID]
		delete(l.pending, p.ID)
		l.mu.Unlock()
		if ch != nil {
			ch <- p
		}
	}
}
func (l *chromeLink) shutdown() {
	l.once.Do(func() { close(l.done); l.conn.Close(); l.chat.Close() })
}
func (l *chromeLink) groupKey(user int64, chat, project string) string {
	return digest([]any{l.salt, user, chat, project})[:32]
}

var TabLimit = errors.New("chrome_tab_limit: reuse tab t1 through t8 with chrome_open")

type chromeFailure string

func (e chromeFailure) Error() string { return string(e) }
func (e chromeFailure) Is(target error) bool {
	if target == Denied {
		return strings.HasPrefix(string(e), "chrome_outside_site") || e == chromeLocalNotShared
	}
	return target == Stale && (strings.HasPrefix(string(e), "chrome_missing") || strings.HasPrefix(string(e), "chrome_reference"))
}

// chromeLocalNotShared is a refused local address under the wide scope. Only
// the user can share one, so the model is told what to ask for.
const chromeLocalNotShared = chromeFailure("chrome_local_not_shared: Chrome is connected to All HTTPS websites, which never includes local addresses. Tell the user to disconnect, open the local page in Chrome, choose This site only in the Manifold extension, and pair again")

var chromeFailures = map[string]chromeFailure{
	"reference":  "chrome_reference_expired: chrome_observe this tab without document, then use fresh refs",
	"missing":    "chrome_missing_tab: use chrome_open within the approved scope to create a background tab",
	"capacity":   "chrome_capacity: use an existing tab or stop unused chat grants",
	"timeout":    "chrome_navigation_timeout: stop retrying this page and report incomplete coverage",
	"navigation": "chrome_navigation_failed: check site permission or skip this page",
	"budget":     "chrome_operation_limit: finish with available results",
	"tab_limit":  chromeFailure(TabLimit.Error()),
}

func (l *chromeLink) exchange(ctx context.Context, b Binding, p chromePacket) (chromePacket, error) {
	var empty chromePacket
	if ctx.Err() != nil || b.Origin != l.site {
		return empty, Denied
	}

	p.ID = rand.Text()
	p.Group = l.groupKey(b.User, b.Chat, b.Project)
	ch := make(chan chromePacket, 1)
	l.mu.Lock()
	p.Lease = l.grants[b.ID]
	if p.Lease == "" {
		l.mu.Unlock()
		return empty, Denied
	}
	l.pending[p.ID] = ch
	// Serialize dispatch with grant removal so a late command cannot
	// reopen a released tab after Stop.
	err := l.send(p)
	l.mu.Unlock()
	defer func() { l.mu.Lock(); delete(l.pending, p.ID); l.mu.Unlock() }()
	if err != nil {
		l.conn.Close()
		return empty, Unavailable
	}
	select {
	case <-l.done:
		return empty, Unavailable
	case <-ctx.Done():
		return empty, ctx.Err()
	case r := <-ch:
		if failure, ok := chromeFailures[r.Status]; ok {
			return empty, failure
		}
		if r.Status == "stale" {
			return empty, Stale
		}
		if r.Status != "ok" || !chromeSiteAllowed(b.Origin, r.Origin) {
			return empty, Denied
		}
		return r, nil
	}
}
func (l *chromeLink) Execute(ctx context.Context, b Binding, c Command, id string) (Output, error) {

	var r chromePacket
	var e error
	var matched *bool
	if c.Action == "wait" {
		// A page can be ready without ever containing the requested text.
		// Poll guarded reads so a miss never discards the extension's tab lease.
		r, matched, e = waitChromeText(ctx, c, func(read Command) (chromePacket, error) {
			return l.exchange(ctx, b, chromePacket{Type: "execute", Operation: rand.Text(), Command: &read})
		})
	} else {
		r, e = l.exchange(ctx, b, chromePacket{Type: "execute", Operation: id, Command: &c})
	}
	// Page state stays in the live connection. Service.Run records bounded
	// driver activity after validating the result.
	if progress := r.Progress; progress != nil {
		switch progress.Kind {
		case "feed", "table", "viewport":
		default:
			return Output{}, Invalid
		}
	}
	if e != nil {
		return Output{}, e
	}
	if r.Document != "" {
		l.mu.Lock()
		if l.grants[b.ID] != "" {
			l.fields[b.ID+c.Tab] = chromePacket{Document: r.Document, Fields: r.Fields}
		}
		l.mu.Unlock()
	}
	return Output{Observation: Observation{Progress: r.Progress, Origin: r.Origin, WaitMatched: matched, Text: r.Text, Document: r.Document, Partial: r.Partial}}, nil
}

// Each observation rotates references. Pin subsequent polls to the fresh
// document so a navigation or user takeover cannot satisfy an older wait.
func waitChromeText(ctx context.Context, c Command, read func(Command) (chromePacket, error)) (chromePacket, *bool, error) {
	query := c.Values[0]
	c.Action, c.Values = "observe", nil
	delays := [...]time.Duration{0, 250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second}
	for i, delay := range delays {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return chromePacket{}, nil, ctx.Err()
			case <-time.After(delay):
			}
		}
		r, err := read(c)
		if err != nil {
			return chromePacket{}, nil, err
		}
		if r.Document == "" {
			return chromePacket{}, nil, Invalid
		}
		matched := strings.Contains(r.Text, query)
		if matched || i == len(delays)-1 {
			return r, &matched, nil
		}
		c.Document = r.Document
	}
	return chromePacket{}, nil, Invalid
}

func (l *chromeLink) Describe(b Binding, c Command) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.fields[b.ID+c.Tab]
	label := p.Fields[c.Ref]
	if c.Document != p.Document || label == "" || len(label) > 180 || strings.ContainsAny(label, "\r\n") {
		return "", Stale
	}
	return label, nil
}
func (l *chromeLink) Verify(ctx context.Context, b Binding, id string) (bool, error) {
	p, e := l.exchange(ctx, b, chromePacket{Type: "verify", Operation: id})
	return p.Verified, e
}
func (l *chromeLink) Release(id string) {
	l.mu.Lock()
	for key := range l.fields {
		if strings.HasPrefix(key, id) {
			delete(l.fields, key)
		}
	}
	grant := l.grants[id]
	delete(l.grants, id)
	l.mu.Unlock()
	l.releaseGrant(grant, true)
}
func (l *chromeLink) releaseGrant(id string, keep bool) {
	if id == "" {
		return
	}
	select {
	case <-l.done:
		return
	default:
	}
	if l.send(chromePacket{Type: "release", Lease: id, KeepTab: keep}) != nil {
		l.conn.Close()
	}
}

// BindTurn lends a chat grant to one orchestrator invocation at a time.
// Calls from an earlier turn cannot claim a later grant or a new connection.
func (c *Chrome) BindTurn(ctx context.Context) {
	c.bindTurn(ctx, false)
}

// BindSpecialistTurn is for tool-enabled specialists selected directly in chat.
// Delegated calls must still inherit the live parent grant.
func (c *Chrome) BindSpecialistTurn(ctx context.Context) {
	c.bindTurn(ctx, true)
}

func (c *Chrome) bindTurn(ctx context.Context, direct bool) {
	a := c.Chat()
	t, _ := ctx.Value(runKey{}).(*turn)
	if a == nil || t == nil {
		return
	}
	role := t.scope.Agent
	if direct {
		if role == "" || role == "delegated" || role == "orchestrator" {
			return
		}
	} else if role != "orchestrator" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	k := session{t.scope.User, t.scope.Chat}
	if p := a.active[k]; !t.closed && !a.closed && p != nil && p.project == t.scope.Project && p.run == "" {
		p.run = t.scope.Run
		t.directChrome = direct
		if !direct && p.origin == ChromeWide {
			t.wide = func() bool {
				a.mu.Lock()
				defer a.mu.Unlock()
				return !a.closed && a.active[k] == p && p.run == t.scope.Run
			}
		}
		t.finish = append(t.finish, func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.active[k] == p && p.run == t.scope.Run {
				a.releaseBinding(k, p)
				p.run = ""
			}
		})
	}
}
