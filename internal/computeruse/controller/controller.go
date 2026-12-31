// Package controller runs autonomous multi-turn desktop operations for native
// chat tools and the desktop panel. The cua-driver handle stays inside this package.
package controller

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	cu "manifold/internal/computeruse"
	"manifold/internal/computeruse/provider"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/procsup"
)

// Routes come from the native runtime. No endpoint or credential is model-supplied.
type Routes struct {
	Project                                                string
	ChatModel                                              string
	Vision                                                 provider.OpenAICompat
	Selector, SelectorProtocol, SelectorModel, SelectorKey string
}

// Lookup resolves active chat model credentials and project scope.
type Lookup func(ctx context.Context, chat string, credentials bool) (Routes, error)

// DispatchedEffect records one irreversible action actually accepted/dispatched
// by the driver (never an action refused prior to dispatch).
type DispatchedEffect struct {
	Step   int    `json:"step"`
	Action string `json:"action"`
	Tool   string `json:"tool"`
	Target string `json:"target,omitempty"`
	Effect string `json:"effect,omitempty"`
}

// Status reports the live or terminal state of a desktop operation.
type Status struct {
	SubmissionAttempted bool
	Bundle              string
	Plans, Images       int
	// Actions counts what was sent to the app, not what the model claims.
	Actions int

	SelectorCalls, SelectorClicks int
	SelectorFallback              string
	// SelectorView is what the selector saw besides text. In comparison mode
	// it gave SelectorAnswers usable answers, and Vision chose the same in
	// SelectorAgreed. The times are averages per call.
	SelectorView                    string
	SelectorAnswers, SelectorAgreed int
	SelectorMs, PlannerMs           int64

	Enabled, Ready    bool
	Active, Verified  bool
	Operation, Chat   string
	Phase, Target     string
	Preview, Approval string
	Case, Vision      string
	Step, Steps       int
	Expires, Deadline int64
	DispatchedEffects []DispatchedEffect
	// Missing names the system permissions that are still to be given.
	Missing []string
	// AppBlocked is true when the last task ended because the system does not
	// let Manifold control Bundle, and that is still so.
	AppBlocked bool
	// PictureProblem says why the last look at the app came without a picture.
	PictureProblem string
}

// DirectChat reports whether the local profile opts into unattended action execution.
func (d *Desktop) DirectChat() bool { return d.directChat }

// Desktop coordinates exclusive local desktop operations, lease fencing, and audit journaling.
type Desktop struct {
	directChat bool
	mu         sync.Mutex
	db         *sql.DB
	lookup     Lookup
	review     func()
	back       comeback
	gm         *cu.GrantManager
	sup        *procsup.Supervisor
	current    *operation
	view       Status
	stopKeys   bool // The emergency stop hotkey is installed.
	closed     bool
	endTest    context.CancelFunc
	stops      uint64
	grace      time.Duration
	setup      *cu.Setup
	wg         sync.WaitGroup
}

type operation struct {
	id     string
	grant  cu.Grant
	scope  *cu.TaskScope
	target cu.Target
	route  routing
	ctx    context.Context
	cancel context.CancelFunc
	done   chan Status
	step   int
	plans  int
	images int
	sent   int // Actions that reached the app, or may have.

	selectorCalls, selectorClicks int
	selectorFallback              string
	reel                          reel
	compare                       comparison

	blind      string
	input      string // Which kinds of input arrived, never what.
	stopped    bool
	dispatched []DispatchedEffect
	pending    *effect
	decision   chan bool
	steer      chan string
	session    interface{ Stop() cu.CancellationTimings }
}

type effect struct {
	nonce        string
	action       string
	tool         string
	target       string
	irreversible bool
	approval     string
	preview      string
	expiry       int64
}

var errDesktop = errors.New("desktop operation unavailable or stale")

// ErrStopped reports that the user stopped desktop control after the caller
// last looked, so the caller must not start another task.
var ErrStopped = errors.New("the user stopped desktop control")

func randomID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func displayRoute(endpoint, model string) string {
	u, e := url.Parse(endpoint)
	if e != nil || model == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ws" && u.Scheme != "wss") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return model + " · " + u.String()
}

// Open opens the desktop operation journal under the profile lock and reconciles
// any interrupted in-flight records from a prior run.
func Open(ctx context.Context, path string, enabled bool, lookup Lookup, review func()) (*Desktop, error) {
	if !enabled {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	db, e := sqlite.Open(ctx, sqlite.Config{Path: path, WAL: true, BusyTimeoutMs: 900})
	if e != nil {
		return nil, e
	}
	pref, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "desktop-chat-mode"))
	d := &Desktop{
		directChat: string(pref) == "direct\n",
		db:         db,
		lookup:     lookup,
		review:     review,
		gm:         cu.NewGrantManager(nil),
		sup:        procsup.New(db, 400*time.Millisecond),
		grace:      alertGrace,
		setup:      cu.NewSetup(filepath.Dir(path)),
		view:       Status{Enabled: enabled, Phase: "idle"},
	}
	if e = sqlite.RunMigration(ctx, db, "desktop_children", procsup.Migrate); e == nil {
		e = sqlite.RunMigration(ctx, db, "desktop_operations", migrateDesktop)
	}
	if e == nil {
		e = sqlite.RunMigration(ctx, db, "desktop_operations_input", migrateInput)
	}
	if e == nil {
		e = sqlite.RunMigration(ctx, db, "desktop_operations_compare", migrateCompare)
	}
	if e == nil {
		_, e = d.sup.Reap(ctx)
	}
	if e == nil {
		e = d.recover(ctx)
	}
	if e != nil || !enabled {
		db.Close()
		return nil, e
	}
	return d, nil
}

// EnableStop marks desktop control ready once the emergency stop hotkey is installed.
func (d *Desktop) EnableStop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopKeys = true
	q, _, _ := d.gm.QuarantineStatus()
	d.view.Ready = !d.closed && !q
}

// Ready reports whether desktop control can start in this launch.
func (d *Desktop) Ready() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.view.Ready
}

// quarantined reports whether the last driver was not confirmed stopped. If so
// it locks desktop control until that driver is gone. The caller holds d.mu and
// a count of d.wg, and its driver session has ended.
func (d *Desktop) quarantined() bool {
	if q, _, _ := d.gm.QuarantineStatus(); !q {
		return false
	}
	d.view.Ready = false
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		d.unlock()
	}()
	return true
}

// unlock waits until every driver process has exited, killing it if needed,
// and only then allows desktop control again. A process that never exits keeps
// it locked.
func (d *Desktop) unlock() {
	d.sup.StopAll()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gm.ClearQuarantine("driver exit confirmed")
	d.view.Ready = d.stopKeys && !d.closed
}

// Close stops any active operation, shuts down driver children, and closes the journal.
func (d *Desktop) Close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	d.view.Ready = false
	d.mu.Unlock()
	d.Stop()
	d.wg.Wait()
	d.sup.StopAll()
	d.db.Close()
}

// Status returns a chat-scoped snapshot of the current desktop operation state.
func (d *Desktop) Status(ctx context.Context, chat string) Status {
	d.mu.Lock()
	v := d.view
	d.mu.Unlock()
	v.Missing = cu.ReadAccess().MissingPages()
	v.AppBlocked = !v.Active && v.Chat == chat && v.Phase == needsPermission &&
		len(v.Missing) == 0 && !cu.AppAccess(v.Bundle)
	if v.Chat != "" && v.Chat != chat {
		(&operation{}).showSelector(&v)
		v.Case = ""
		v.Target = ""
		v.Preview = ""
		v.Approval = ""
		if !v.Active {
			v.Verified = false
			v.Phase = "idle"
			v.PictureProblem = ""
		}
	}
	if v.Active {
		if v.Chat != chat {
			v.Preview = ""
			v.Approval = ""
			v.Target = ""
		}
		return v
	}
	v.Vision = ""
	if chat != "" && d.lookup != nil {
		if routes, e := d.lookup(ctx, chat, false); e == nil {
			v.Vision = displayRoute(routes.Vision.BaseURL, routes.Vision.DefaultModel)
		}
	}
	return v
}

// StartDesktop launches a natural-language desktop operation from the native panel.
func (d *Desktop) StartDesktop(ctx context.Context, chat, request, _ string, _ bool) error {
	scope, err := cu.ParseTask(request)
	if err != nil {
		return err
	}
	return d.start(ctx, chat, scope, nil, d.Stops())
}

func (d *Desktop) start(ctx context.Context, chat string, scope *cu.TaskScope, done chan Status, stops uint64) error {
	if d.lookup == nil || chat == "" || scope == nil {
		return errDesktop
	}
	routes, e := d.lookup(ctx, chat, true)
	if e != nil {
		return errDesktop
	}
	vision := displayRoute(routes.Vision.BaseURL, routes.Vision.DefaultModel)
	if vision == "" {
		return errors.New("configure a chat model for desktop control")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stops != stops {
		return ErrStopped
	}
	if !d.view.Ready || d.current != nil || d.endTest != nil || d.closed {
		return errDesktop
	}
	runID := randomID()
	opID := randomID()
	g, e := d.gm.MintLocal(cu.MintRequest{
		UserID:       "local",
		SessionID:    chat,
		ProjectID:    routes.Project,
		RunID:        runID,
		ApprovedApps: []string{scope.Bundle},
		Ceiling:      cu.EffectReviewedButton,
	})
	if e != nil {
		return errDesktop
	}
	selector, shadow, strategy, view := desktopSelector(routes, opID, g.ExpiresAt)
	if _, e := d.db.ExecContext(ctx, `INSERT INTO cu_operations(id,run_id,strategy,scope,target,status,step,epoch,created,updated) VALUES(?,?,?,?,?,'running',0,0,unixepoch(),unixepoch())`, opID, runID, strategy, scope.Bundle, scope.Bundle); e != nil {
		d.gm.Revoke(g.ID)
		return e
	}
	parent := context.Background()
	if done != nil {
		parent = ctx
	}
	opCtx, cancel := context.WithDeadline(parent, g.ExpiresAt)
	o := &operation{
		id:       opID,
		grant:    g,
		scope:    scope,
		target:   cu.Target{Bundle: scope.Bundle},
		ctx:      opCtx,
		cancel:   cancel,
		done:     done,
		decision: make(chan bool, 1),
		steer:    make(chan string, 8),
		route: routing{
			selector: selector, shadow: shadow, view: view,
			directChat: done != nil && d.directChat,
			model:      routes.Vision,
			session:    opID,
			expires:    g.ExpiresAt,
		},
	}
	if selector != nil {
		o.compare.view = cmp.Or(view, "text")
	}
	d.current = o
	d.view = Status{
		Enabled:   true,
		Ready:     true,
		Active:    true,
		Phase:     "starting",
		Chat:      chat,
		Bundle:    scope.Bundle,
		Case:      scope.Bundle,
		Operation: opID,
		Steps:     cu.DefaultMaxSteps,
		Deadline:  g.ExpiresAt.UnixMilli(),
		Vision:    vision,
	}
	d.wg.Add(1)
	go d.run(o)
	return nil
}

// Stops counts how often the user stopped desktop control. A caller that acts
// on its own reads it before it begins, and starts nothing once it changed.
func (d *Desktop) Stops() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stops
}

// Stop cancels the currently running desktop operation and fences its driver
// session. It also counts with no operation running, because an agent may be
// about to start the next one.
func (d *Desktop) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stops++
	if d.endTest != nil {
		d.endTest()
	}
	if o := d.current; o != nil && o.ctx.Err() == nil {
		d.view.Phase = "stopping"
		o.stopped = true
		o.cancel()
		d.gm.Revoke(o.grant.ID)
		if o.session != nil {
			go o.session.Stop()
		}
	}
}

// Steer queues a live user instruction to be injected into the active desktop
// operation on its next turn without aborting the run.
func (d *Desktop) Steer(chat, message string) error {
	if d == nil {
		return errDesktop
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		return errors.New("steering message is empty")
	}
	if len(msg) > 1000 {
		msg = msg[:1000]
	}
	d.mu.Lock()
	o := d.current
	activeChat := d.view.Chat
	d.mu.Unlock()
	if o == nil || o.steer == nil || (chat != "" && activeChat != "" && activeChat != chat) {
		return errDesktop
	}
	select {
	case o.steer <- msg:
		return nil
	default:
		return errors.New("steering queue is full")
	}
}

// Decide approves or denies a pending irreversible action review prompt.
func (d *Desktop) Decide(chat, id string, allow bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.current
	if o == nil || id == "" || d.view.Phase != "waiting" || d.view.Approval != id || chat != o.grant.SessionID || o.ctx.Err() != nil || time.Now().UnixMilli() >= d.view.Expires {
		return errDesktop
	}
	d.view.Phase = "resuming"
	d.view.Approval = ""
	d.view.Preview = ""
	o.decision <- allow
	return nil
}

func (d *Desktop) phase(o *operation, phase string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current == o && o.ctx.Err() == nil {
		d.view.Phase = phase
		d.view.Step = o.step
		d.view.Plans = o.plans
		o.showSelector(&d.view)
		d.view.Images = o.images
		d.view.PictureProblem = o.blind
	}
}

func (d *Desktop) awaitApproval(o *operation, f *effect) (bool, string) {
	d.mu.Lock()
	if o.ctx.Err() != nil {
		d.mu.Unlock()
		return false, "stopped"
	}
	o.pending = f
	d.view.Phase = "waiting"
	d.view.Approval = f.approval
	d.view.Preview = f.preview
	d.view.Expires = f.expiry
	d.mu.Unlock()
	if d.review != nil {
		d.review()
	}
	select {
	case <-o.ctx.Done():
		return false, "stopped"
	case <-time.After(time.Until(time.UnixMilli(f.expiry))):
		return false, "expired"
	case allow := <-o.decision:
		if !allow {
			return false, "denied"
		}
		return true, ""
	}
}
