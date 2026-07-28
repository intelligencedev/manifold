package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	// NotificationStatusUnavailable means the operating system notification
	// service could not be initialized for this application.
	NotificationStatusUnavailable = "unavailable"
	// NotificationStatusAuthorized means the user has granted notification access.
	NotificationStatusAuthorized = "authorized"
	// NotificationStatusNotAuthorized means notification access has not been granted.
	NotificationStatusNotAuthorized = "not-authorized"
)

type desktopNotificationRuntime struct {
	initialize           func(context.Context) error
	cleanup              func(context.Context)
	isAvailable          func(context.Context) bool
	checkAuthorization   func(context.Context) (bool, error)
	requestAuthorization func(context.Context) (bool, error)
	send                 func(context.Context, runtime.NotificationOptions) error
	onResponse           func(context.Context, func(runtime.NotificationResult))
}

// DesktopNotifications owns the narrow native-notification bridge used by the
// desktop UI. Authorization is requested only through RequestAuthorization.
type DesktopNotifications struct {
	mu          sync.RWMutex
	ctx         context.Context
	initialized bool
	native      desktopNotificationRuntime
	emitEvent   desktopNavigationEventEmitter
	activate    func()
	now         func() time.Time
}

// NewDesktopNotifications constructs the native notification bridge. The
// optional activation callback raises the application when a notification is
// opened.
func NewDesktopNotifications(activate func()) *DesktopNotifications {
	return &DesktopNotifications{
		native: desktopNotificationRuntime{
			initialize:           runtime.InitializeNotifications,
			cleanup:              runtime.CleanupNotifications,
			isAvailable:          runtime.IsNotificationAvailable,
			checkAuthorization:   runtime.CheckNotificationAuthorization,
			requestAuthorization: runtime.RequestNotificationAuthorization,
			send:                 runtime.SendNotification,
			onResponse:           runtime.OnNotificationResponse,
		},
		emitEvent: runtime.EventsEmit,
		activate:  activate,
		now:       time.Now,
	}
}

// Startup initializes the operating-system notification service without
// requesting user authorization.
func (n *DesktopNotifications) Startup(ctx context.Context) error {
	if !n.native.isAvailable(ctx) {
		return nil
	}
	if err := n.native.initialize(ctx); err != nil {
		return fmt.Errorf("desktop: initialize notifications: %w", err)
	}

	n.mu.Lock()
	n.ctx = ctx
	n.initialized = true
	n.mu.Unlock()
	n.native.onResponse(ctx, n.handleResponse)
	return nil
}

// Shutdown releases notification resources owned by the desktop host.
func (n *DesktopNotifications) Shutdown() {
	n.mu.Lock()
	ctx := n.ctx
	initialized := n.initialized
	n.ctx = nil
	n.initialized = false
	n.mu.Unlock()
	if initialized && ctx != nil {
		n.native.cleanup(ctx)
	}
}

// AuthorizationStatus returns the current native authorization state without
// showing an operating-system permission prompt.
func (n *DesktopNotifications) AuthorizationStatus() (string, error) {
	ctx, initialized := n.runtimeContext()
	if !initialized || !n.native.isAvailable(ctx) {
		return NotificationStatusUnavailable, nil
	}
	authorized, err := n.native.checkAuthorization(ctx)
	if err != nil {
		return NotificationStatusNotAuthorized, fmt.Errorf("desktop: check notification authorization: %w", err)
	}
	if authorized {
		return NotificationStatusAuthorized, nil
	}
	return NotificationStatusNotAuthorized, nil
}

// RequestAuthorization explicitly asks the operating system for notification
// access. It must be called only in response to a user action.
func (n *DesktopNotifications) RequestAuthorization() (bool, error) {
	ctx, initialized := n.runtimeContext()
	if !initialized || !n.native.isAvailable(ctx) {
		return false, nil
	}
	authorized, err := n.native.requestAuthorization(ctx)
	if err != nil {
		return false, fmt.Errorf("desktop: request notification authorization: %w", err)
	}
	return authorized, nil
}

// SendRunCompleted sends a notification for a successfully completed chat run
// when native authorization is still active. It returns false when native
// notifications are unavailable or unauthorized.
func (n *DesktopNotifications) SendRunCompleted(sessionID, sessionName, body string) (bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false, fmt.Errorf("desktop: notification session ID is required")
	}
	if len(sessionID) > 512 || strings.IndexFunc(sessionID, unicode.IsControl) >= 0 {
		return false, fmt.Errorf("desktop: notification session ID is invalid")
	}
	if len(sessionName) > 4096 || len(body) > 64*1024 {
		return false, fmt.Errorf("desktop: notification content is too large")
	}
	ctx, initialized := n.runtimeContext()
	if !initialized || !n.native.isAvailable(ctx) {
		return false, nil
	}
	authorized, err := n.native.checkAuthorization(ctx)
	if err != nil {
		return false, fmt.Errorf("desktop: check notification authorization: %w", err)
	}
	if !authorized {
		return false, nil
	}

	sessionName = truncateNotificationText(normalizeNotificationText(sessionName), 80)
	body = truncateNotificationText(normalizeNotificationText(body), 320)
	if body == "" {
		body = "Your Manifold response is ready."
	}
	digest := sha256.Sum256([]byte(sessionID))
	identifier := fmt.Sprintf("chat-run-%s-%d", hex.EncodeToString(digest[:8]), n.now().UnixNano())
	options := runtime.NotificationOptions{
		ID:       identifier,
		Title:    "Response ready",
		Subtitle: sessionName,
		Body:     body,
		Data: map[string]interface{}{
			"route":     "/chat",
			"sessionId": sessionID,
		},
	}
	if err := n.native.send(ctx, options); err != nil {
		return false, fmt.Errorf("desktop: send completion notification: %w", err)
	}
	return true, nil
}

// SendApprovalRequested sends a notification for a command awaiting approval.
// A blocked run is more urgent than a finished one -- nothing progresses until
// the user answers -- so this is surfaced even though it interrupts.
func (n *DesktopNotifications) SendApprovalRequested(sessionID, sessionName, command string) (bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false, fmt.Errorf("desktop: notification session ID is required")
	}
	if len(sessionID) > 512 || strings.IndexFunc(sessionID, unicode.IsControl) >= 0 {
		return false, fmt.Errorf("desktop: notification session ID is invalid")
	}
	if len(sessionName) > 4096 || len(command) > 64*1024 {
		return false, fmt.Errorf("desktop: notification content is too large")
	}
	ctx, initialized := n.runtimeContext()
	if !initialized || !n.native.isAvailable(ctx) {
		return false, nil
	}
	authorized, err := n.native.checkAuthorization(ctx)
	if err != nil {
		return false, fmt.Errorf("desktop: check notification authorization: %w", err)
	}
	if !authorized {
		return false, nil
	}

	sessionName = truncateNotificationText(normalizeNotificationText(sessionName), 80)
	command = truncateNotificationText(normalizeNotificationText(command), 320)
	if command == "" {
		command = "A command is waiting for your approval."
	}
	digest := sha256.Sum256([]byte(sessionID))
	identifier := fmt.Sprintf("chat-run-approval-%s-%d", hex.EncodeToString(digest[:8]), n.now().UnixNano())
	options := runtime.NotificationOptions{
		ID:       identifier,
		Title:    "Approval needed",
		Subtitle: sessionName,
		Body:     command,
		Data: map[string]interface{}{
			"route":     "/chat",
			"sessionId": sessionID,
		},
	}
	if err := n.native.send(ctx, options); err != nil {
		return false, fmt.Errorf("desktop: send approval notification: %w", err)
	}
	return true, nil
}

func (n *DesktopNotifications) runtimeContext() (context.Context, bool) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.ctx, n.initialized && n.ctx != nil
}

func (n *DesktopNotifications) handleResponse(result runtime.NotificationResult) {
	if result.Error != nil || !notificationOpensChat(result.Response) {
		return
	}
	if n.activate != nil {
		n.activate()
	}
	ctx, initialized := n.runtimeContext()
	if initialized {
		n.emitEvent(ctx, desktopDeepLinkEvent, "/chat")
	}
}

func notificationOpensChat(response runtime.NotificationResponse) bool {
	if route, ok := response.UserInfo["route"].(string); ok {
		return route == "/chat"
	}
	return strings.HasPrefix(response.ID, "chat-run-")
}

func normalizeNotificationText(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func truncateNotificationText(value string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	runes := []rune(value)
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}
