package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func newTestDesktopNotifications() *DesktopNotifications {
	notifications := NewDesktopNotifications(nil)
	notifications.native = desktopNotificationRuntime{
		initialize: func(context.Context) error { return nil },
		cleanup:    func(context.Context) {},
		isAvailable: func(context.Context) bool {
			return true
		},
		checkAuthorization: func(context.Context) (bool, error) {
			return true, nil
		},
		requestAuthorization: func(context.Context) (bool, error) {
			return true, nil
		},
		send:       func(context.Context, runtime.NotificationOptions) error { return nil },
		onResponse: func(context.Context, func(runtime.NotificationResult)) {},
	}
	return notifications
}

func TestDesktopNotificationsStartupAndShutdown(t *testing.T) {
	t.Parallel()
	notifications := newTestDesktopNotifications()
	initialized := false
	cleanedUp := false
	responseRegistered := false
	notifications.native.initialize = func(context.Context) error {
		initialized = true
		return nil
	}
	notifications.native.cleanup = func(context.Context) { cleanedUp = true }
	notifications.native.onResponse = func(_ context.Context, callback func(runtime.NotificationResult)) {
		responseRegistered = callback != nil
	}

	if err := notifications.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !initialized || !responseRegistered {
		t.Fatalf("Startup() initialized = %t, response registered = %t", initialized, responseRegistered)
	}
	notifications.Shutdown()
	if !cleanedUp {
		t.Fatal("Shutdown() did not release notification resources")
	}
	if status, err := notifications.AuthorizationStatus(); err != nil || status != NotificationStatusUnavailable {
		t.Fatalf("AuthorizationStatus() after shutdown = %q, %v", status, err)
	}
}

func TestDesktopNotificationsStartupUnavailableAndError(t *testing.T) {
	t.Parallel()

	unavailable := newTestDesktopNotifications()
	unavailable.native.isAvailable = func(context.Context) bool { return false }
	if err := unavailable.Startup(context.Background()); err != nil {
		t.Fatalf("unavailable Startup() error = %v", err)
	}
	if status, err := unavailable.AuthorizationStatus(); err != nil || status != NotificationStatusUnavailable {
		t.Fatalf("unavailable AuthorizationStatus() = %q, %v", status, err)
	}

	failing := newTestDesktopNotifications()
	failing.native.initialize = func(context.Context) error { return errors.New("native failure") }
	if err := failing.Startup(context.Background()); err == nil || !strings.Contains(err.Error(), "native failure") {
		t.Fatalf("failing Startup() error = %v", err)
	}
}

func TestDesktopNotificationsAuthorization(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		authorized bool
		status     string
	}{
		{name: "authorized", authorized: true, status: NotificationStatusAuthorized},
		{name: "not authorized", authorized: false, status: NotificationStatusNotAuthorized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			notifications := newTestDesktopNotifications()
			notifications.native.checkAuthorization = func(context.Context) (bool, error) {
				return test.authorized, nil
			}
			notifications.native.requestAuthorization = func(context.Context) (bool, error) {
				return test.authorized, nil
			}
			if err := notifications.Startup(context.Background()); err != nil {
				t.Fatal(err)
			}
			status, err := notifications.AuthorizationStatus()
			if err != nil || status != test.status {
				t.Fatalf("AuthorizationStatus() = %q, %v; want %q", status, err, test.status)
			}
			granted, err := notifications.RequestAuthorization()
			if err != nil || granted != test.authorized {
				t.Fatalf("RequestAuthorization() = %t, %v", granted, err)
			}
		})
	}
}

func TestDesktopNotificationsAuthorizationErrors(t *testing.T) {
	t.Parallel()
	notifications := newTestDesktopNotifications()
	notifications.native.checkAuthorization = func(context.Context) (bool, error) {
		return false, errors.New("check failed")
	}
	if err := notifications.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := notifications.AuthorizationStatus(); err == nil || !strings.Contains(err.Error(), "check failed") {
		t.Fatalf("AuthorizationStatus() error = %v", err)
	}
	notifications.native.requestAuthorization = func(context.Context) (bool, error) {
		return false, errors.New("request failed")
	}
	if _, err := notifications.RequestAuthorization(); err == nil || !strings.Contains(err.Error(), "request failed") {
		t.Fatalf("RequestAuthorization() error = %v", err)
	}
}

func TestDesktopNotificationsSendRunCompleted(t *testing.T) {
	t.Parallel()
	notifications := newTestDesktopNotifications()
	notifications.now = func() time.Time { return time.Unix(0, 42) }
	var sent runtime.NotificationOptions
	notifications.native.send = func(_ context.Context, options runtime.NotificationOptions) error {
		sent = options
		return nil
	}
	if err := notifications.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}

	delivered, err := notifications.SendRunCompleted(
		"session-one",
		"  Architecture\n review  ",
		strings.Repeat("result ", 80),
	)
	if err != nil || !delivered {
		t.Fatalf("SendRunCompleted() = %t, %v", delivered, err)
	}
	if sent.ID == "" || sent.Title != "Response ready" || sent.Subtitle != "Architecture review" {
		t.Fatalf("notification = %#v", sent)
	}
	if len([]rune(sent.Body)) > 320 || !strings.HasSuffix(sent.Body, "…") {
		t.Fatalf("notification body was not truncated: %q", sent.Body)
	}
	if sent.Data["route"] != "/chat" || sent.Data["sessionId"] != "session-one" {
		t.Fatalf("notification data = %#v", sent.Data)
	}
}

func TestDesktopNotificationsSendRunCompletedRequiresAuthorization(t *testing.T) {
	t.Parallel()
	notifications := newTestDesktopNotifications()
	notifications.native.checkAuthorization = func(context.Context) (bool, error) {
		return false, nil
	}
	sent := false
	notifications.native.send = func(context.Context, runtime.NotificationOptions) error {
		sent = true
		return nil
	}
	if err := notifications.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	delivered, err := notifications.SendRunCompleted("session-one", "Chat", "Done")
	if err != nil || delivered || sent {
		t.Fatalf("SendRunCompleted() = %t, %v; sent = %t", delivered, err, sent)
	}
	if _, err := notifications.SendRunCompleted(" ", "Chat", "Done"); err == nil {
		t.Fatal("SendRunCompleted() accepted an empty session ID")
	}
	if _, err := notifications.SendRunCompleted("session\none", "Chat", "Done"); err == nil {
		t.Fatal("SendRunCompleted() accepted a control character in the session ID")
	}
	if _, err := notifications.SendRunCompleted("session-one", "Chat", strings.Repeat("x", 64*1024+1)); err == nil {
		t.Fatal("SendRunCompleted() accepted an oversized body")
	}
}

func TestDesktopNotificationsOpenResponseActivatesChat(t *testing.T) {
	t.Parallel()
	activated := false
	notifications := newTestDesktopNotifications()
	notifications.activate = func() { activated = true }
	var route string
	notifications.emitEvent = func(_ context.Context, eventName string, data ...interface{}) {
		if eventName == desktopDeepLinkEvent && len(data) == 1 {
			route, _ = data[0].(string)
		}
	}
	var respond func(runtime.NotificationResult)
	notifications.native.onResponse = func(_ context.Context, callback func(runtime.NotificationResult)) {
		respond = callback
	}
	if err := notifications.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	respond(runtime.NotificationResult{Response: runtime.NotificationResponse{
		ID:       "chat-run-one",
		UserInfo: map[string]interface{}{"route": "/chat"},
	}})
	if !activated || route != "/chat" {
		t.Fatalf("notification response activated = %t, route = %q", activated, route)
	}

	activated = false
	route = ""
	respond(runtime.NotificationResult{Response: runtime.NotificationResponse{
		ID:       "other",
		UserInfo: map[string]interface{}{"route": "/settings"},
	}})
	if activated || route != "" {
		t.Fatalf("untrusted response activated = %t, route = %q", activated, route)
	}
}

func TestDesktopNotificationsSendApprovalRequested(t *testing.T) {
	t.Parallel()
	notifications := newTestDesktopNotifications()
	notifications.now = func() time.Time { return time.Unix(0, 42) }
	var sent runtime.NotificationOptions
	notifications.native.send = func(_ context.Context, options runtime.NotificationOptions) error {
		sent = options
		return nil
	}
	if err := notifications.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}

	delivered, err := notifications.SendApprovalRequested(
		"session-one",
		"  Architecture\n review  ",
		strings.Repeat("curl ", 200),
	)
	if err != nil || !delivered {
		t.Fatalf("SendApprovalRequested() = %t, %v", delivered, err)
	}
	if sent.ID == "" || sent.Title != "Approval needed" || sent.Subtitle != "Architecture review" {
		t.Fatalf("notification = %#v", sent)
	}
	if len([]rune(sent.Body)) > 320 || !strings.HasSuffix(sent.Body, "…") {
		t.Fatalf("notification body was not truncated: %q", sent.Body)
	}
	if sent.Data["route"] != "/chat" || sent.Data["sessionId"] != "session-one" {
		t.Fatalf("notification data = %#v", sent.Data)
	}
}

func TestDesktopNotificationsSendApprovalRequestedRejectsBadSession(t *testing.T) {
	t.Parallel()
	notifications := newTestDesktopNotifications()
	if err := notifications.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := notifications.SendApprovalRequested("", "Session", "curl"); err == nil {
		t.Fatal("SendApprovalRequested() with empty session ID = nil error")
	}
	if _, err := notifications.SendApprovalRequested("bad\x00id", "Session", "curl"); err == nil {
		t.Fatal("SendApprovalRequested() with control characters = nil error")
	}
}
