package sandbox

import (
	"context"
	"strings"
	"sync"
)

type baseDirCtxKey struct{}

type authorizedRootCtxKey struct{}

// Context keys for session and project identifiers.
type sessionIDCtxKey struct{}
type projectIDCtxKey struct{}
type objectiveIDCtxKey struct{}
type roomIDCtxKey struct{}
type routeTargetCtxKey struct{}
type matrixOutboxCtxKey struct{}

// MatrixDispatchFunc delivers a Matrix message immediately when attached to a
// MatrixOutbox.
type MatrixDispatchFunc func(context.Context, MatrixMessage) error

// Context key for forwarding auth cookies to internal service calls.
type authCookieCtxKey struct{}

// MatrixMessage describes a queued outbound Matrix room message.
type MatrixMessage struct {
	RoomID string `json:"room_id"`
	Text   string `json:"text"`
}

// MatrixOutbox stores Matrix room messages queued during one request.
type MatrixOutbox struct {
	mu       sync.Mutex
	messages []MatrixMessage
	dispatch MatrixDispatchFunc
}

// NewMatrixOutbox constructs an empty Matrix outbox.
func NewMatrixOutbox(options ...func(*MatrixOutbox)) *MatrixOutbox {
	outbox := &MatrixOutbox{messages: make([]MatrixMessage, 0, 4)}
	for _, option := range options {
		if option != nil {
			option(outbox)
		}
	}
	return outbox
}

// WithMatrixDispatchHandler attaches an immediate Matrix delivery handler to a
// MatrixOutbox while preserving the recorded message snapshot.
func WithMatrixDispatchHandler(handler MatrixDispatchFunc) func(*MatrixOutbox) {
	return func(outbox *MatrixOutbox) {
		if outbox == nil {
			return
		}
		outbox.dispatch = handler
	}
}

// Add queues a Matrix message when room ID and text are both non-empty.
func (o *MatrixOutbox) Add(roomID, text string) {
	_ = o.Dispatch(context.Background(), roomID, text)
}

// Dispatch records a Matrix message and, when configured, immediately forwards
// it to the attached Matrix delivery handler.
func (o *MatrixOutbox) Dispatch(ctx context.Context, roomID, text string) error {
	if o == nil {
		return nil
	}
	roomID = strings.TrimSpace(roomID)
	text = strings.TrimSpace(text)
	if roomID == "" || text == "" {
		return nil
	}
	message := MatrixMessage{RoomID: roomID, Text: text}
	o.mu.Lock()
	o.messages = append(o.messages, message)
	handler := o.dispatch
	o.mu.Unlock()
	if handler != nil {
		return handler(ctx, message)
	}
	return nil
}

// Messages returns a snapshot of queued Matrix messages.
func (o *MatrixOutbox) Messages() []MatrixMessage {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]MatrixMessage, len(o.messages))
	copy(out, o.messages)
	return out
}

// WithBaseDir attaches a per-request/per-run base directory to ctx.
// Tools that operate on the filesystem should prefer this value over
// their default configured workdir.
func WithBaseDir(ctx context.Context, dir string) context.Context {
	if ctx == nil {
		return context.WithValue(context.Background(), baseDirCtxKey{}, dir)
	}
	return context.WithValue(ctx, baseDirCtxKey{}, dir)
}

// WithAuthorizedRoot attaches a base directory that a component has already
// validated as a legitimate project root, and authorizes tools to operate under
// it even though it lies outside the configured workdir.
//
// Mounted desktop projects are arbitrary host folders registered at runtime, so
// a startup-time allow-list cannot name them. Only a caller that resolved and
// verified the mount — today the workspace manager — should use this; anything
// else must use WithBaseDir and stay inside the configured roots.
func WithAuthorizedRoot(ctx context.Context, dir string) context.Context {
	return context.WithValue(WithBaseDir(ctx, dir), authorizedRootCtxKey{}, dir)
}

// AuthorizedRootFromContext returns a root previously authorized with
// WithAuthorizedRoot. The boolean is false when no value is present.
func AuthorizedRootFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	if v := ctx.Value(authorizedRootCtxKey{}); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

// WithSessionID attaches a chat session identifier to ctx.
// Tools like ask_agent can use this to inherit the current session.
func WithSessionID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		return context.WithValue(context.Background(), sessionIDCtxKey{}, id)
	}
	return context.WithValue(ctx, sessionIDCtxKey{}, id)
}

// WithProjectID attaches a project identifier to ctx.
// Tools like ask_agent can use this to inherit the current project scope.
func WithProjectID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		return context.WithValue(context.Background(), projectIDCtxKey{}, id)
	}
	return context.WithValue(ctx, projectIDCtxKey{}, id)
}

// WithObjectiveID attaches the current objective identifier to ctx.
func WithObjectiveID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		return context.WithValue(context.Background(), objectiveIDCtxKey{}, id)
	}
	return context.WithValue(ctx, objectiveIDCtxKey{}, id)
}

// WithRoomID attaches a Matrix room identifier to ctx.
func WithRoomID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		return context.WithValue(context.Background(), roomIDCtxKey{}, id)
	}
	return context.WithValue(ctx, roomIDCtxKey{}, id)
}

// WithRouteTarget attaches a Matrix route target to ctx.
func WithRouteTarget(ctx context.Context, id string) context.Context {
	if ctx == nil {
		return context.WithValue(context.Background(), routeTargetCtxKey{}, id)
	}
	return context.WithValue(ctx, routeTargetCtxKey{}, id)
}

// WithMatrixOutbox attaches a Matrix outbox to ctx.
func WithMatrixOutbox(ctx context.Context, outbox *MatrixOutbox) context.Context {
	if ctx == nil {
		return context.WithValue(context.Background(), matrixOutboxCtxKey{}, outbox)
	}
	return context.WithValue(ctx, matrixOutboxCtxKey{}, outbox)
}

// SessionIDFromContext returns the session ID previously set with
// WithSessionID. The boolean is false if no value is present.
func SessionIDFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	if v := ctx.Value(sessionIDCtxKey{}); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

// ProjectIDFromContext returns the project ID previously set with
// WithProjectID. The boolean is false if no value is present.
func ProjectIDFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	if v := ctx.Value(projectIDCtxKey{}); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

// ObjectiveIDFromContext returns the objective ID previously set with
// WithObjectiveID. The boolean is false if no value is present.
func ObjectiveIDFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	if v := ctx.Value(objectiveIDCtxKey{}); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

// RoomIDFromContext returns the room ID previously set with WithRoomID.
func RoomIDFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	if v := ctx.Value(roomIDCtxKey{}); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

// RouteTargetFromContext returns the route target previously set with WithRouteTarget.
func RouteTargetFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	if v := ctx.Value(routeTargetCtxKey{}); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

// MatrixOutboxFromContext returns the Matrix outbox previously set with WithMatrixOutbox.
func MatrixOutboxFromContext(ctx context.Context) (*MatrixOutbox, bool) {
	if ctx == nil {
		return nil, false
	}
	if v := ctx.Value(matrixOutboxCtxKey{}); v != nil {
		if outbox, ok := v.(*MatrixOutbox); ok && outbox != nil {
			return outbox, true
		}
	}
	return nil, false
}

// BaseDirFromContext returns the base directory previously set with
// WithBaseDir. The boolean is false if no value is present.
func BaseDirFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	if v := ctx.Value(baseDirCtxKey{}); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

// ResolveBaseDir returns the base directory from context when available,
// otherwise returns defaultDir.
func ResolveBaseDir(ctx context.Context, defaultDir string) string {
	if v, ok := BaseDirFromContext(ctx); ok {
		return v
	}
	return defaultDir
}

// WithAuthCookie attaches an auth cookie (name=value) to ctx for forwarding
// to internal service calls like delegate_to_team.
func WithAuthCookie(ctx context.Context, cookie string) context.Context {
	if ctx == nil {
		return context.WithValue(context.Background(), authCookieCtxKey{}, cookie)
	}
	return context.WithValue(ctx, authCookieCtxKey{}, cookie)
}

// AuthCookieFromContext returns the auth cookie previously set with
// WithAuthCookie. The boolean is false if no value is present.
func AuthCookieFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	if v := ctx.Value(authCookieCtxKey{}); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s, true
		}
	}
	return "", false
}
