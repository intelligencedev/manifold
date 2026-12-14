package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

type fakeNotifier struct {
	startupErr   error
	authorized   bool
	authorizeErr error
	sendErr      error
	sent         []notifications.NotificationOptions
	respond      func(notifications.NotificationResult)
	shutdowns    int
}

func (f *fakeNotifier) ServiceStartup(context.Context, application.ServiceOptions) error {
	return f.startupErr
}

func (f *fakeNotifier) ServiceShutdown() error {
	f.shutdowns++
	return nil
}

func (f *fakeNotifier) CheckNotificationAuthorization() (bool, error) {
	return f.authorized, f.authorizeErr
}

func (f *fakeNotifier) RequestNotificationAuthorization() (bool, error) {
	return f.authorized, f.authorizeErr
}

func (f *fakeNotifier) SendNotification(options notifications.NotificationOptions) error {
	f.sent = append(f.sent, options)
	return f.sendErr
}

func (f *fakeNotifier) OnNotificationResponse(callback func(notifications.NotificationResult)) {
	f.respond = callback
}

func startNotifications(t *testing.T, native *fakeNotifier) *DesktopNotifications {
	t.Helper()
	bridge := &DesktopNotifications{
		native:     native,
		navigation: NewDesktopNavigation(func(string, ...any) bool { return false }),
		activate:   func() {},
		now:        func() time.Time { return time.Unix(0, 42) },
	}
	require.NoError(t, bridge.ServiceStartup(t.Context(), application.ServiceOptions{}))
	return bridge
}

func TestDesktopNotificationsLifecycle(t *testing.T) {
	t.Parallel()
	native := &fakeNotifier{authorized: true}
	bridge := startNotifications(t, native)
	status, err := bridge.AuthorizationStatus()
	require.NoError(t, err)
	assert.Equal(t, NotificationStatusAuthorized, status)

	require.NoError(t, bridge.ServiceShutdown())
	require.NoError(t, bridge.ServiceShutdown())
	assert.Equal(t, 1, native.shutdowns)
	status, err = bridge.AuthorizationStatus()
	require.NoError(t, err)
	assert.Equal(t, NotificationStatusUnavailable, status)
}

func TestDesktopNotificationsStartupFailureOnlyDisablesNotifications(t *testing.T) {
	t.Parallel()
	native := &fakeNotifier{startupErr: errors.New("no bundle"), authorized: true}
	bridge := startNotifications(t, native)

	status, err := bridge.AuthorizationStatus()
	require.NoError(t, err)
	assert.Equal(t, NotificationStatusUnavailable, status)
	granted, err := bridge.RequestAuthorization()
	require.NoError(t, err)
	assert.False(t, granted)
	delivered, err := bridge.SendRunCompleted("session-one", "Chat", "Done")
	require.NoError(t, err)
	assert.False(t, delivered)
	require.NoError(t, bridge.ServiceShutdown())
	assert.Zero(t, native.shutdowns)
}

func TestDesktopNotificationsAuthorization(t *testing.T) {
	t.Parallel()
	for authorized, want := range map[bool]string{
		true:  NotificationStatusAuthorized,
		false: NotificationStatusNotAuthorized,
	} {
		bridge := startNotifications(t, &fakeNotifier{authorized: authorized})
		status, err := bridge.AuthorizationStatus()
		require.NoError(t, err)
		assert.Equal(t, want, status)
		granted, err := bridge.RequestAuthorization()
		require.NoError(t, err)
		assert.Equal(t, authorized, granted)
	}
}

func TestDesktopNotificationsReportNativeErrors(t *testing.T) {
	t.Parallel()
	bridge := startNotifications(t, &fakeNotifier{authorizeErr: errors.New("check failed")})
	_, err := bridge.AuthorizationStatus()
	require.ErrorContains(t, err, "check failed")
	_, err = bridge.RequestAuthorization()
	require.ErrorContains(t, err, "check failed")
	_, err = bridge.SendRunCompleted("session-one", "Chat", "Done")
	require.ErrorContains(t, err, "check failed")

	bridge = startNotifications(t, &fakeNotifier{authorized: true, sendErr: errors.New("send failed")})
	_, err = bridge.SendRunCompleted("session-one", "Chat", "Done")
	require.ErrorContains(t, err, "send failed")
}

func TestDesktopNotificationsSend(t *testing.T) {
	t.Parallel()
	type send func(*DesktopNotifications, string, string, string) (bool, error)
	tests := []struct {
		name      string
		send      send
		title     string
		idPrefix  string
		emptyBody string
	}{
		{
			name: "run completed", send: (*DesktopNotifications).SendRunCompleted,
			title: "Response ready", idPrefix: "chat-run-", emptyBody: "Your Manifold response is ready.",
		},
		{
			name: "approval requested", send: (*DesktopNotifications).SendApprovalRequested,
			title: "Approval needed", idPrefix: "chat-run-approval-", emptyBody: "A command is waiting for your approval.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			native := &fakeNotifier{authorized: true}
			bridge := startNotifications(t, native)
			delivered, err := tt.send(bridge, "session-one", "  Architecture\n review  ", strings.Repeat("result ", 80))
			require.NoError(t, err)
			require.True(t, delivered)
			sent := native.sent[0]
			assert.True(t, strings.HasPrefix(sent.ID, tt.idPrefix), sent.ID)
			assert.Equal(t, tt.title, sent.Title)
			assert.Equal(t, "Architecture review", sent.Subtitle)
			assert.LessOrEqual(t, len([]rune(sent.Body)), 320)
			assert.True(t, strings.HasSuffix(sent.Body, "…"), sent.Body)
			assert.Equal(t, map[string]any{"route": "/chat", "sessionId": "session-one"}, sent.Data)

			_, err = tt.send(bridge, "session-one", "Chat", " ")
			require.NoError(t, err)
			assert.Equal(t, tt.emptyBody, native.sent[1].Body)

			for name, args := range map[string][3]string{
				"empty session":   {" ", "Chat", "Done"},
				"control session": {"session\none", "Chat", "Done"},
				"long session":    {strings.Repeat("s", 513), "Chat", "Done"},
				"long name":       {"session-one", strings.Repeat("n", 4097), "Done"},
				"long body":       {"session-one", "Chat", strings.Repeat("x", 64*1024+1)},
			} {
				_, err := tt.send(bridge, args[0], args[1], args[2])
				require.Error(t, err, name)
			}

			native.authorized = false
			delivered, err = tt.send(bridge, "session-one", "Chat", "Done")
			require.NoError(t, err)
			assert.False(t, delivered)
			assert.Len(t, native.sent, 2)
		})
	}
}

func TestDesktopNotificationsResponseOpensChat(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		result notifications.NotificationResult
		opens  bool
	}{
		{name: "route", opens: true, result: notifications.NotificationResult{Response: notifications.NotificationResponse{
			ID: "chat-run-one", UserInfo: map[string]any{"route": "/chat"},
		}}},
		{name: "identifier only", opens: true, result: notifications.NotificationResult{Response: notifications.NotificationResponse{
			ID: "chat-run-one",
		}}},
		{name: "other route", result: notifications.NotificationResult{Response: notifications.NotificationResponse{
			ID: "other", UserInfo: map[string]any{"route": "/settings"},
		}}},
		{name: "error", result: notifications.NotificationResult{Error: errors.New("bad payload")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			native := &fakeNotifier{authorized: true}
			bridge := startNotifications(t, native)
			activated := false
			bridge.activate = func() { activated = true }

			native.respond(tt.result)
			assert.Equal(t, tt.opens, activated)
			// The UI was not ready, so the route waits for it.
			want := ""
			if tt.opens {
				want = "/chat"
			}
			assert.Equal(t, want, bridge.navigation.FrontendReady())
		})
	}
}
