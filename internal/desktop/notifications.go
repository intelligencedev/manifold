package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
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

// notifier is the part of the Wails notification service the app uses.
type notifier interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
	ServiceShutdown() error
	CheckNotificationAuthorization() (bool, error)
	RequestNotificationAuthorization() (bool, error)
	SendNotification(notifications.NotificationOptions) error
	OnNotificationResponse(func(notifications.NotificationResult))
}

// DesktopNotifications owns the narrow native-notification bridge used by the
// desktop UI. Authorization is requested only through RequestAuthorization.
type DesktopNotifications struct {
	native     notifier
	navigation *DesktopNavigation
	activate   func()
	now        func() time.Time
	ready      atomic.Bool
}

// NewDesktopNotifications constructs the native notification bridge. Opening a
// chat notification calls activate and then shows the chat through navigation.
func NewDesktopNotifications(navigation *DesktopNavigation, activate func()) *DesktopNotifications {
	return &DesktopNotifications{
		native:     notifications.New(),
		navigation: navigation,
		activate:   activate,
		now:        time.Now,
	}
}

// ServiceStartup initializes the operating-system notification service without
// requesting user authorization. Wails stops the app when a service fails to
// start, so a failure only makes notifications unavailable.
func (n *DesktopNotifications) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	n.native.OnNotificationResponse(n.handleResponse)
	if err := n.native.ServiceStartup(ctx, options); err != nil {
		log.Printf("initialize desktop notifications: %v", err)
		return nil
	}
	n.ready.Store(true)
	return nil
}

// ServiceShutdown releases notification resources owned by the desktop host.
func (n *DesktopNotifications) ServiceShutdown() error {
	if !n.ready.Swap(false) {
		return nil
	}
	return n.native.ServiceShutdown()
}

// AuthorizationStatus returns the current native authorization state without
// showing an operating-system permission prompt.
func (n *DesktopNotifications) AuthorizationStatus() (string, error) {
	if !n.ready.Load() {
		return NotificationStatusUnavailable, nil
	}
	authorized, err := n.native.CheckNotificationAuthorization()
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
	if !n.ready.Load() {
		return false, nil
	}
	authorized, err := n.native.RequestNotificationAuthorization()
	if err != nil {
		return false, fmt.Errorf("desktop: request notification authorization: %w", err)
	}
	return authorized, nil
}

// SendRunCompleted sends a notification for a successfully completed chat run
// when native authorization is still active. It returns false when native
// notifications are unavailable or unauthorized.
func (n *DesktopNotifications) SendRunCompleted(sessionID, sessionName, body string) (bool, error) {
	return n.sendChat(chatNotification{
		idPrefix:    "chat-run",
		title:       "Response ready",
		sessionID:   sessionID,
		sessionName: sessionName,
		body:        body,
		emptyBody:   "Your Manifold response is ready.",
	})
}

// SendApprovalRequested sends a notification for a command awaiting approval.
// A blocked run is more urgent than a finished one -- nothing progresses until
// the user answers -- so this is surfaced even though it interrupts.
func (n *DesktopNotifications) SendApprovalRequested(sessionID, sessionName, command string) (bool, error) {
	return n.sendChat(chatNotification{
		idPrefix:    "chat-run-approval",
		title:       "Approval needed",
		sessionID:   sessionID,
		sessionName: sessionName,
		body:        command,
		emptyBody:   "A command is waiting for your approval.",
	})
}

type chatNotification struct {
	idPrefix    string
	title       string
	sessionID   string
	sessionName string
	body        string
	emptyBody   string
}

func (n *DesktopNotifications) sendChat(chat chatNotification) (bool, error) {
	sessionID := strings.TrimSpace(chat.sessionID)
	if sessionID == "" {
		return false, fmt.Errorf("desktop: notification session ID is required")
	}
	if len(sessionID) > 512 || strings.IndexFunc(sessionID, unicode.IsControl) >= 0 {
		return false, fmt.Errorf("desktop: notification session ID is invalid")
	}
	if len(chat.sessionName) > 4096 || len(chat.body) > 64*1024 {
		return false, fmt.Errorf("desktop: notification content is too large")
	}
	if !n.ready.Load() {
		return false, nil
	}
	authorized, err := n.native.CheckNotificationAuthorization()
	if err != nil {
		return false, fmt.Errorf("desktop: check notification authorization: %w", err)
	}
	if !authorized {
		return false, nil
	}

	body := truncateNotificationText(normalizeNotificationText(chat.body), 320)
	if body == "" {
		body = chat.emptyBody
	}
	digest := sha256.Sum256([]byte(sessionID))
	if err := n.native.SendNotification(notifications.NotificationOptions{
		ID:       fmt.Sprintf("%s-%s-%d", chat.idPrefix, hex.EncodeToString(digest[:8]), n.now().UnixNano()),
		Title:    chat.title,
		Subtitle: truncateNotificationText(normalizeNotificationText(chat.sessionName), 80),
		Body:     body,
		Data: map[string]any{
			"route":     chatRoute,
			"sessionId": sessionID,
		},
	}); err != nil {
		return false, fmt.Errorf("desktop: send chat notification: %w", err)
	}
	return true, nil
}

func (n *DesktopNotifications) handleResponse(result notifications.NotificationResult) {
	if result.Error != nil || !notificationOpensChat(result.Response) {
		return
	}
	n.activate()
	n.navigation.open(chatRoute)
}

func notificationOpensChat(response notifications.NotificationResponse) bool {
	if route, ok := response.UserInfo["route"].(string); ok {
		return route == chatRoute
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
