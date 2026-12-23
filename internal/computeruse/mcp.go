package computeruse

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"manifold/internal/procsup"
)

var (
	// ErrMCPClosed reports that the MCP client has been closed or fenced.
	ErrMCPClosed = errors.New("computeruse: mcp session closed or fenced")
	// ErrMCPUnanswered reports a call that was sent but whose reply never came,
	// so nobody knows whether it took effect.
	ErrMCPUnanswered = errors.New("computeruse: the driver did not answer")
	// ErrMCPToolDenied reports a tool call outside the Stage 1 read-only allowlist.
	ErrMCPToolDenied = errors.New("computeruse: mcp tool denied by Stage 1 read-only policy")
	// ErrMCPFrameTooLarge reports an incoming JSON-RPC frame exceeding MaxFrameBytes.
	ErrMCPFrameTooLarge = errors.New("computeruse: mcp frame exceeded maximum size")
	// ErrMCPWriteTimeout reports a blocked pipe write terminated by the watchdog.
	ErrMCPWriteTimeout = errors.New("computeruse: mcp pipe write timed out and session was fenced")
	// ErrMCPFenceFault reports that cancellation could not confirm writer quiescence
	// or helper termination; the lease must remain quarantined.
	ErrMCPFenceFault = errors.New("computeruse: mcp cancellation fault; lease quarantined")
)

// CancellationState tracks the explicit lifecycle of Stop/fencing.
type CancellationState string

const (
	CancelIdle     CancellationState = "idle"
	CancelStopping CancellationState = "stopping"
	CancelStopped  CancellationState = "stopped"
	CancelFault    CancellationState = "fault"
)

// isImmutableReadOnlyTool defines the unmodifiable Stage 1 read-only MCP tool
// allowlist. Callers may only narrow this set, never widen it.
func isImmutableReadOnlyTool(name string) bool {
	switch name {
	case "list_apps",
		"list_windows",
		"get_window_state",
		"check_permissions":
		return true
	default:
		return false
	}
}

// DefaultStage1ReadOnlyTools returns a fresh copy of the immutable Stage 1
// read-only MCP tool allowlist.
func DefaultStage1ReadOnlyTools() map[string]bool {
	return map[string]bool{
		"list_apps":         true,
		"list_windows":      true,
		"get_window_state":  true,
		"check_permissions": true,
	}
}

// narrowStage1Tools computes the strict intersection of requested with the
// immutable Stage 1 read-only tool allowlist.
func narrowStage1Tools(requested map[string]bool) map[string]bool {
	if requested == nil {
		return DefaultStage1ReadOnlyTools()
	}
	out := make(map[string]bool, len(requested))
	for name, ok := range requested {
		if ok && isImmutableReadOnlyTool(name) {
			out[name] = true
		}
	}
	return out
}

// MCPOptions configures the private stdio MCP client.
type MCPOptions struct {
	MaxFrameBytes int
	WriteTimeout  time.Duration
	FenceTimeout  time.Duration
	// AllowedTools may only narrow the immutable Stage 1 read-only allowlist.
	// Any mutating or unknown tool name is ignored and remains denied.
	AllowedTools map[string]bool
	LeaseEpoch   uint64
	// LeaseCheck validates the live desktop lease and backing grant immediately
	// before transport admission of every tool call.
	LeaseCheck func(epoch uint64) error
	// CaptureConsent lets a capture show the system's own consent question. The
	// embedded driver looks for that consent under its own bundle, although the
	// system records it for Manifold, so without this it refuses every capture.
	CaptureConsent bool
	// OnQuarantine is invoked when Stop/fencing ends in CancelFault so the
	// caller can retain desktop lease quarantine.
	OnQuarantine func(reason string)
}

// CancellationTimings records separate timestamps and confirmation status for
// Stop/fence audits (§5). AcknowledgedAt is set only when state == CancelStopped.
type CancellationTimings struct {
	State             CancellationState `json:"state"`
	RequestedAt       time.Time         `json:"requestedAt"`
	AdmissionClosedAt time.Time         `json:"admissionClosedAt"`
	LastWriteAt       time.Time         `json:"lastWriteAt,omitempty"`
	AcknowledgedAt    time.Time         `json:"acknowledgedAt,omitempty"`
	FencedByWatchdog  bool              `json:"fencedByWatchdog"`
	TimedOut          bool              `json:"timedOut"`
	Quarantined       bool              `json:"quarantined"`
	ActiveWriters     int               `json:"activeWriters"`
	CloseCompleted    bool              `json:"closeCompleted"`
	KillCompleted     bool              `json:"killCompleted"`
	KillError         string            `json:"killError,omitempty"`
	FaultReason       string            `json:"faultReason,omitempty"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// MCPToolInfo describes a tool returned by tools/list.
type MCPToolInfo struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

// MCPClient is a minimal, dependency-free private stdio JSON-RPC 2.0 MCP client.
// One writer owns the output pipe. Stop/Fence closes admission immediately,
// cancels pending waiters, starts the fence watchdog BEFORE potentially blocking
// cleanup calls, tracks actual underlying write goroutines, and acknowledges
// CancelStopped only when writes are quiescent, pipes are closed, and helper
// termination has succeeded.
type MCPClient struct {
	stdin        io.WriteCloser
	stdout       io.ReadCloser
	kill         func() error
	maxFrame     int
	writeTimeout time.Duration
	fenceTimeout time.Duration
	allowedTools map[string]bool
	epoch        uint64
	leaseCheck   func(epoch uint64) error
	onQuarantine func(reason string)

	nextID atomic.Int64

	// short state lock: never held across I/O or waits.
	mu               sync.Mutex
	state            CancellationState
	closed           bool
	fenced           bool
	generation       uint64
	activeWriteCount int
	writesQuiescent  chan struct{} // created when stopping with activeWriteCount > 0
	lastWriteAt      time.Time
	pending          map[int64]chan rpcResponse
	readerDone       chan struct{}
	stopStarted      bool
	stopDone         chan struct{}
	timings          CancellationTimings

	// writeMu serializes writes to stdin. Watchdog and Stop never acquire writeMu.
	writeMu sync.Mutex
}

// NewMCPClient constructs an MCPClient over private pipes or in-memory streams.
func NewMCPClient(stdout io.ReadCloser, stdin io.WriteCloser, kill func() error, opts MCPOptions) *MCPClient {
	if opts.MaxFrameBytes <= 0 {
		opts.MaxFrameBytes = DefaultMaxFrameBytes
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = 500 * time.Millisecond
	}
	if opts.FenceTimeout <= 0 {
		opts.FenceTimeout = FenceBudget
	}
	if kill == nil {
		kill = func() error { return nil }
	}
	c := &MCPClient{
		stdin:        stdin,
		stdout:       stdout,
		kill:         kill,
		maxFrame:     opts.MaxFrameBytes,
		writeTimeout: opts.WriteTimeout,
		fenceTimeout: opts.FenceTimeout,
		allowedTools: narrowStage1Tools(opts.AllowedTools),
		epoch:        opts.LeaseEpoch,
		leaseCheck:   opts.LeaseCheck,
		onQuarantine: opts.OnQuarantine,
		state:        CancelIdle,
		pending:      map[int64]chan rpcResponse{},
		readerDone:   make(chan struct{}),
		stopDone:     make(chan struct{}),
	}
	go c.readLoop()
	return c
}

// StartMCPProcess verifies cfg via VerifyDriverBinary, rejects inherited
// unsafe env overrides, checks the live lease before launch, launches the helper
// under procsup with private stdio pipes and MinimalEnv, and returns a connected
// MCPClient bound to the lease.
func StartMCPProcess(ctx context.Context, sup *procsup.Supervisor, runID string, cfg DriverTrustConfig, args []string, opts MCPOptions) (*MCPClient, TrustReport, error) {
	if opts.LeaseCheck == nil || opts.LeaseEpoch == 0 || opts.OnQuarantine == nil {
		return nil, TrustReport{}, ErrLeaseStale
	}
	if !validMCPArgs(args) {
		return nil, TrustReport{}, ErrMCPToolDenied
	}
	if sup == nil {
		return nil, TrustReport{}, errors.New("computeruse: supervisor is required")
	}
	if opts.LeaseCheck != nil {
		if err := opts.LeaseCheck(opts.LeaseEpoch); err != nil {
			return nil, TrustReport{}, err
		}
	}
	if err := RejectEnvOverrides(os.Environ()); err != nil {
		return nil, TrustReport{}, err
	}
	rep, err := VerifyDriverBinary(ctx, cfg)
	if err != nil {
		return nil, rep, err
	}
	cmd := exec.Command(rep.CanonicalPath, args...)
	cmd.Env = driverEnv(os.Environ(), opts.CaptureConsent)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, rep, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, rep, err
	}
	// Discard child stderr so private diagnostics cannot leak uncontrolled payloads.
	cmd.Stderr = io.Discard

	proc, err := sup.Start(ctx, runID, cmd)
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, rep, fmt.Errorf("computeruse: start supervised helper: %w", err)
	}
	client := NewMCPClient(stdout, stdin, proc.Stop, opts)
	return client, rep, nil
}

// Initialize performs the MCP initialize handshake and sends notifications/initialized.
func (c *MCPClient) Initialize(ctx context.Context, clientName, clientVersion string) (json.RawMessage, error) {
	params := map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo": map[string]string{
			"name":    clientName,
			"version": clientVersion,
		},
	}
	res, err := c.call(ctx, "initialize", params, false)
	if err != nil {
		return nil, err
	}
	if err := c.notify(ctx, "notifications/initialized", map[string]any{}); err != nil {
		return nil, err
	}
	return res, nil
}

// ListTools calls tools/list and returns declared tool metadata.
func (c *MCPClient) ListTools(ctx context.Context) ([]MCPToolInfo, error) {
	raw, err := c.call(ctx, "tools/list", map[string]any{}, true)
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []MCPToolInfo `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("computeruse: decode tools/list: %w", err)
	}
	return out.Tools, nil
}

// CallReadOnlyTool enforces both the immutable Stage 1 read-only allowlist and
// the narrowed session allowlist, plus live lease validation before admission.
func (c *MCPClient) CallReadOnlyTool(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	if !isImmutableReadOnlyTool(name) || !c.allowedTools[name] {
		return nil, fmt.Errorf("%w: %q", ErrMCPToolDenied, name)
	}
	// A read RPC can also prompt for TCC, probe pixels or write an image to disk.
	safe := map[string]any{}
	for k, v := range args {
		switch name {
		case "get_window_state":
			switch k {
			case "pid", "window_id", "include_screenshot", "tree_format", "max_elements", "screenshot_format", "max_depth":
			default:
				return nil, ErrMCPToolDenied
			}
		default:
			return nil, ErrMCPToolDenied
		}
		safe[k] = v
	}
	if name == "check_permissions" {
		safe["prompt"] = false
		safe["probe_direct_capture"] = false
	}
	if name == "get_window_state" {
		if _, ok := safe["include_screenshot"]; !ok {
			safe["include_screenshot"] = false
		} else if safe["include_screenshot"] == true {
			// Preserve the logical-to-backing-pixel transform used by masking.
			// The driver's default long-edge cap silently resizes large windows.
			safe["max_image_dimension"] = 0
		}
	}
	args = safe
	return c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	}, true)
}

// CallTool invokes an MCP tool on the private driver session with live lease
// validation before transport admission. Callers are responsible for enforcing
// application/window scope and argument validation.
func (c *MCPClient) CallTool(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	if args == nil {
		args = map[string]any{}
	}
	return c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	}, true)
}

func driverEnv(base []string, captureConsent bool) []string {
	env := MinimalEnv(base)
	if captureConsent {
		env = append(env, "CUA_DRIVER_ALLOW_CAPTURE_CONSENT_ALERT=1")
	}
	return env
}

func validMCPArgs(args []string) bool {
	if len(args) == 0 || args[0] != "mcp" {
		return false
	}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--direct", "--embedded":
		case "--host-bundle-id":
			if i+1 >= len(args) || args[i+1] == "" {
				return false
			}
			i++
		default:
			return false
		}
	}
	return true
}

func (c *MCPClient) notify(ctx context.Context, method string, params any) error {
	payload, err := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: method, Params: params})
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return c.writeFrame(ctx, payload, false)
}

func (c *MCPClient) call(ctx context.Context, method string, params any, checkLease bool) (json.RawMessage, error) {
	if checkLease && c.leaseCheck != nil {
		if err := c.leaseCheck(c.epoch); err != nil {
			return nil, err
		}
	}
	id := c.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	c.mu.Lock()
	if c.closed || c.fenced {
		c.mu.Unlock()
		return nil, ErrMCPClosed
	}
	gen := c.generation
	c.pending[id] = ch
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	payload, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')

	if err := c.writeFrameWithGen(ctx, gen, payload, checkLease); err != nil {
		return nil, err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("%w: %w", ErrMCPUnanswered, ErrMCPClosed)
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("computeruse: mcp error %d", resp.Error.Code)
		}
		return resp.Result, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", ErrMCPUnanswered, ctx.Err())
	}
}

func (c *MCPClient) writeFrame(ctx context.Context, frame []byte, checkLease bool) error {
	c.mu.Lock()
	if c.closed || c.fenced {
		c.mu.Unlock()
		return ErrMCPClosed
	}
	gen := c.generation
	c.mu.Unlock()
	return c.writeFrameWithGen(ctx, gen, frame, checkLease)
}

func (c *MCPClient) writeFrameWithGen(ctx context.Context, expectedGen uint64, frame []byte, checkLease bool) error {
	acquired := make(chan struct{})
	go func() {
		c.writeMu.Lock()
		close(acquired)
	}()
	select {
	case <-acquired:
		defer c.writeMu.Unlock()
	case <-ctx.Done():
		go func() {
			<-acquired
			c.writeMu.Unlock()
		}()
		return ctx.Err()
	}

	// Revalidate live lease immediately before transport admission (outside c.mu).
	if checkLease && c.leaseCheck != nil {
		if err := c.leaseCheck(c.epoch); err != nil {
			return err
		}
	}

	// Atomically check admission/generation and increment the TRUE underlying
	// writer count before launching the write goroutine.
	c.mu.Lock()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return err
	}
	if c.closed || c.fenced || c.generation != expectedGen {
		c.mu.Unlock()
		return ErrMCPClosed
	}
	c.activeWriteCount++
	c.mu.Unlock()

	writeFinished := make(chan error, 1)
	go func() {
		defer func() {
			c.mu.Lock()
			c.activeWriteCount--
			if c.activeWriteCount == 0 && c.writesQuiescent != nil {
				close(c.writesQuiescent)
				c.writesQuiescent = nil
			}
			c.mu.Unlock()
		}()
		n, err := c.stdin.Write(frame)
		if n > 0 {
			c.mu.Lock()
			c.lastWriteAt = time.Now()
			if c.stopStarted {
				c.timings.LastWriteAt = c.lastWriteAt
			}
			c.mu.Unlock()
		}
		if n != len(frame) && err == nil {
			err = io.ErrShortWrite
		}
		writeFinished <- err
	}()

	timer := time.NewTimer(c.writeTimeout)
	defer timer.Stop()

	select {
	case err := <-writeFinished:
		if err != nil {
			c.startStop(true)
			return fmt.Errorf("computeruse: mcp write failed: %w", err)
		}
		return nil
	case <-timer.C:
		c.startStop(true)
		return ErrMCPWriteTimeout
	case <-ctx.Done():
		// The frame may be out already.
		c.startStop(true)
		return fmt.Errorf("%w: %w", ErrMCPUnanswered, ctx.Err())
	}
}

func (c *MCPClient) readLoop() {
	defer func() {
		c.mu.Lock()
		c.closed = true
		c.fenced = true
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.mu.Unlock()
		close(c.readerDone)
	}()

	r := bufio.NewReaderSize(c.stdout, 64<<10)
	for {
		line, err := readBoundedLine(r, c.maxFrame)
		if err != nil {
			return
		}
		if len(line) == 0 {
			continue
		}
		var resp rpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}
		if resp.ID == nil {
			continue
		}
		c.mu.Lock()
		ch, ok := c.pending[*resp.ID]
		if ok {
			delete(c.pending, *resp.ID)
		}
		c.mu.Unlock()
		if ok {
			ch <- resp
		}
	}
}

func readBoundedLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var out []byte
	for {
		frag, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		if len(out)+len(frag) > maxBytes {
			return nil, ErrMCPFrameTooLarge
		}
		out = append(out, frag...)
		if !isPrefix {
			return out, nil
		}
	}
}

// Stop closes admission immediately, cancels all pending requests, starts the
// fence watchdog before potentially blocking cleanup calls, and waits up to
// FenceTimeout for actual writer quiescence, pipe closure and clean helper
// termination. Concurrent callers wait for the same stop operation and observe
// identical CancellationTimings. AcknowledgedAt is set only for CancelStopped.
func (c *MCPClient) Stop() CancellationTimings {
	c.startStop(false)
	<-c.stopDone
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.timings
}

// startStop initiates the single stop/fence sequence without blocking on I/O
// or writeMu. When called from the write watchdog, byWatchdog is true.
func (c *MCPClient) startStop(byWatchdog bool) {
	c.mu.Lock()
	if c.stopStarted {
		if byWatchdog {
			c.timings.FencedByWatchdog = true
		}
		c.mu.Unlock()
		return
	}
	c.stopStarted = true
	now := time.Now()
	c.state = CancelStopping
	c.timings = CancellationTimings{
		State:            CancelStopping,
		RequestedAt:      now,
		LastWriteAt:      c.lastWriteAt,
		FencedByWatchdog: byWatchdog,
	}
	c.closed = true
	c.fenced = true
	c.generation++
	c.timings.AdmissionClosedAt = time.Now()

	var writesDone chan struct{}
	if c.activeWriteCount > 0 {
		writesDone = make(chan struct{})
		c.writesQuiescent = writesDone
	} else {
		writesDone = make(chan struct{})
		close(writesDone)
	}
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()

	go c.runStopWatchdog(writesDone)
}

func (c *MCPClient) runStopWatchdog(writesDone chan struct{}) {
	// Start the fence deadline BEFORE launching potentially blocking Close/kill calls.
	timer := time.NewTimer(time.Until(c.timings.RequestedAt.Add(c.fenceTimeout)))
	defer timer.Stop()

	stdinDone := make(chan struct{})
	stdoutDone := make(chan struct{})
	killDone := make(chan error, 1)

	go func() {
		defer close(stdinDone)
		_ = c.stdin.Close()
	}()
	go func() {
		defer close(stdoutDone)
		_ = c.stdout.Close()
	}()
	go func() {
		killDone <- c.kill()
	}()

	var (
		writesOK bool
		stdinOK  bool
		stdoutOK bool
		killOK   bool
		killErr  error
		timedOut bool
	)

	// Drain initial closed state cleanly before waiting.
	for !(writesOK && stdinOK && stdoutOK && killOK) && !timedOut {
		var wCh, inCh, outCh chan struct{}
		var kCh chan error
		if !writesOK {
			wCh = writesDone
		}
		if !stdinOK {
			inCh = stdinDone
		}
		if !stdoutOK {
			outCh = stdoutDone
		}
		if !killOK {
			kCh = killDone
		}
		select {
		case <-wCh:
			writesOK = true
		case <-inCh:
			stdinOK = true
		case <-outCh:
			stdoutOK = true
		case killErr = <-kCh:
			killOK = true
		case <-timer.C:
			timedOut = true
		}
	}

	var quarantineReason string
	c.mu.Lock()
	c.timings.ActiveWriters = c.activeWriteCount
	c.timings.CloseCompleted = stdinOK && stdoutOK
	c.timings.KillCompleted = killOK
	if killErr != nil {
		c.timings.KillError = "helper termination failed"
	}

	switch {
	case timedOut || c.activeWriteCount > 0 || !stdinOK || !stdoutOK || !killOK:
		c.state = CancelFault
		c.timings.State = CancelFault
		c.timings.TimedOut = timedOut
		c.timings.FencedByWatchdog = true
		c.timings.Quarantined = true
		c.timings.AcknowledgedAt = time.Time{} // NEVER acknowledge an unconfirmed fence.
		switch {
		case c.activeWriteCount > 0:
			quarantineReason = "active_writer_not_quiescent"
		case !killOK:
			quarantineReason = "helper_termination_timed_out"
		case !stdinOK || !stdoutOK:
			quarantineReason = "pipe_close_timed_out"
		default:
			quarantineReason = "fence_deadline_exceeded"
		}
		c.timings.FaultReason = quarantineReason
	case killErr != nil:
		c.state = CancelFault
		c.timings.State = CancelFault
		c.timings.Quarantined = true
		c.timings.AcknowledgedAt = time.Time{} // NEVER acknowledge failed helper termination.
		quarantineReason = "helper_termination_failed"
		c.timings.FaultReason = quarantineReason
	default:
		c.state = CancelStopped
		c.timings.State = CancelStopped
		c.timings.AcknowledgedAt = time.Now()
	}
	onQ := c.onQuarantine
	c.mu.Unlock()

	if quarantineReason != "" && onQ != nil {
		onQ(quarantineReason)
	}
	close(c.stopDone)
}

// State returns the current CancellationState.
func (c *MCPClient) State() CancellationState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// IsClosed reports whether admission is closed or fenced.
func (c *MCPClient) IsClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed || c.fenced
}

// IsQuarantined reports whether cancellation ended in an unconfirmed fault.
func (c *MCPClient) IsQuarantined() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.timings.Quarantined
}

// ActiveWriters returns the number of underlying stdin.Write calls currently executing.
func (c *MCPClient) ActiveWriters() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeWriteCount
}
