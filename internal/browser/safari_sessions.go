package browser

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"sync"
	"time"

	"manifold/internal/signals"
)

// SafariSessions holds at most one grant, like the single paired companion.
// The bearer secret travels over a private child pipe, never tool arguments.
type SafariSessions struct {
	mu        sync.Mutex
	closed    bool
	sleeping  bool
	grant     *safariGrant
	transport func(context.Context, string) string
}
type safariGrant struct {
	recorder signals.Recorder
	scope    Scope
	secret   string
	until    time.Time
	used     map[string]bool
	ctx      context.Context
	cancel   context.CancelFunc
	timer    *time.Timer
	dispatch chan struct{}
}

var countsCode = regexp.MustCompile("^[0-9]{8}$")
var countsResponse = regexp.MustCompile("^count ([0-9]{1,6})\\n$")

// NewSafariSessions creates an initially unarmed session broker.
func NewSafariSessions() *SafariSessions {
	var health SafariHealth
	return &SafariSessions{transport: func(ctx context.Context, line string) string {
		return health.invoke(ctx, func(ctx context.Context, app, pin string) string {
			return executeProbe(ctx, app, pin, probeID, line)
		})
	}}
}

// Arm redeems a short-lived code issued by the paired companion.
func (s *SafariSessions) Arm(ctx context.Context, user int64, chat, project, code string) (err error) {
	start := time.Now()
	defer func() { activity(ctx, signals.BrowserSafari, signals.BrowserGrant, start, err) }()
	if s == nil || chat == "" || project == "" || !countsCode.MatchString(code) {
		return Denied
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return Unavailable
	}
	token := hex.EncodeToString(key[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.sleeping {
		return Denied
	}
	until := time.Now().Add(5 * time.Minute)
	if s.transport(ctx, "grant "+token+" "+code) != "granted\n" || ctx.Err() != nil {
		return Denied
	}
	s.clearLocked()
	g := &safariGrant{recorder: signals.RecorderFrom(ctx), scope: Scope{User: user, Chat: chat, Project: project, Agent: "orchestrator"}, secret: token, until: until, used: map[string]bool{}}
	g.dispatch = make(chan struct{}, 1)
	g.ctx, g.cancel = context.WithCancel(context.Background())
	g.timer = time.AfterFunc(time.Until(until), func() { s.release(g) })
	s.grant = g
	return nil
}
func (s *SafariSessions) clearLocked() {
	if s.grant != nil {
		activity(signals.WithRecorder(context.Background(), s.grant.recorder), signals.BrowserSafari, signals.BrowserStop, time.Now(), nil)
		s.grant.cancel()
		s.grant.timer.Stop()
		s.grant = nil
	}
}
func (s *SafariSessions) release(g *safariGrant) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grant == g {
		s.clearLocked()
	}
}

// Stop invalidates the chat's grant and cancels any outstanding check.
func (s *SafariSessions) Stop(user int64, chat string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.grant; g != nil && g.scope.User == user && g.scope.Chat == chat {
		s.clearLocked()
	}
}

// Active reports the local grant only. Safari checks its own pairing on every call.
func (s *SafariSessions) Active(user int64, chat, project string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.grant
	return g != nil && g.scope.User == user && g.scope.Chat == chat && g.scope.Project == project && time.Now().Before(g.until)
}

// SetSleeping cancels active work and requires a new grant on wake.
func (s *SafariSessions) SetSleeping(sleeping bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sleeping = sleeping
	if sleeping {
		s.clearLocked()
	}
}

// Close revokes outstanding work and permanently disables grants on shutdown.
func (s *SafariSessions) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.clearLocked()
}

// StartTurn binds the pending grant before the first model request. A turn
// cannot inherit a later grant, even if the first one went unused.
func (s *SafariSessions) StartTurn(ctx context.Context, user int64, chat, project, agent string) (context.Context, func()) {
	ctx, finish := StartTurn(ctx, user, chat, project, agent)
	if s == nil {
		return ctx, finish
	}
	t := ctx.Value(runKey{}).(*turn)
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.grant
	if g != nil && g.scope.Run == "" && time.Now().Before(g.until) {
		scope := g.scope
		scope.Run = t.scope.Run
		if scope == t.scope {
			g.scope = scope
			t.finish = append(t.finish, func() { s.release(g) })
		}
	}
	return ctx, finish
}

// Serialize before allocating sequence numbers. A parallel tool batch must
// never deliver sequence 2 to the companion before sequence 1.
func (s *SafariSessions) claim(ctx context.Context, t *turn, id string) (*safariGrant, int, error) {
	s.mu.Lock()
	g := s.grant
	eligible := g != nil && g.scope == t.scope
	s.mu.Unlock()
	if !eligible {
		return nil, 0, Denied
	}
	select {
	case g.dispatch <- struct{}{}:
	case <-ctx.Done():
		return nil, 0, Denied
	case <-g.ctx.Done():
		return nil, 0, Denied
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.closed || ctx.Err() != nil || s.grant != g || g.ctx.Err() != nil || !time.Now().Before(g.until) || g.used[id] || len(g.used) >= 16 {
		<-g.dispatch
		return nil, 0, Denied
	}
	g.used[id] = true
	return g, len(g.used), nil
}
func (s *SafariSessions) call(ctx context.Context, action string) (response any, callErr error) {
	op := execution{driver: signals.BrowserSafari, action: signals.BrowserCount}
	defer op.finish(ctx, &Observation{}, &callErr)
	t, _ := ctx.Value(runKey{}).(*turn)
	id, _ := ctx.Value(callKey{}).(string)
	if t == nil || id == "" || ctx.Err() != nil {
		return nil, Denied
	}
	g, n, err := s.claim(ctx, t, id)
	if err != nil {
		return nil, err
	}
	defer func() { <-g.dispatch }()
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	off := context.AfterFunc(g.ctx, cancel)
	defer off()
	op.started = time.Now()
	result := s.transport(child, fmt.Sprintf("%s %s %d", action, g.secret, n))
	matches := countsResponse.FindStringSubmatch(result)
	if matches == nil || child.Err() != nil || g.ctx.Err() != nil {
		s.release(g)
		return nil, Unavailable
	}
	count, err := strconv.Atoi(matches[1])
	if err != nil || count > 100000 {
		return nil, Invalid
	}
	receipt := rand.Text()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || g.ctx.Err() != nil {
		return nil, Stale
	}
	t.results[receipt] = func(ctx context.Context) ([]byte, []byte) {
		if ctx.Err() != nil || g.ctx.Err() != nil || time.Now().After(g.until) {
			return []byte(`{"error":"stale_browser_binding"}`), nil
		}
		b, _ := json.Marshal(map[string]any{"action": action, "count": count})
		return b, nil
	}
	return map[string]string{"browser_result": receipt, "action": action}, nil
}
