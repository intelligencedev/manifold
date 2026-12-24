package controller

import (
	"testing"

	cu "manifold/internal/computeruse"

	"github.com/stretchr/testify/require"
)

func TestLikelyIrreversible(t *testing.T) {
	t.Parallel()
	const mail, messages, safari = "com.apple.mail", "com.apple.MobileSMS", "com.apple.Safari"
	snap := cu.WindowSnapshot{
		Bounds: cu.Rect{X: 100, Y: 100, W: 400, H: 300}, ScreenshotWidth: 800, ScreenshotHeight: 600,
		Elements: []cu.Element{
			{Token: "group", Role: "AXGroup", Title: "Toolbar", Frame: cu.Rect{X: 100, Y: 100, W: 400, H: 50}},
			{Token: "send", Role: "AXButton", Title: "Send", Frame: cu.Rect{X: 110, Y: 110, W: 40, H: 20}},
			{Token: "sent", Role: "AXButton", Title: "Sent"},
			{Token: "long", Role: "AXButton", Label: "Delete conversation with Dana and Sam"},
			{Token: "news", Role: "AXLink", Title: "Delete these five apps today, experts say"},
			{Token: "link", Role: "AXLink", Title: "Delete account"},
			{Token: "back", Role: "AXMenuItem", Title: "Send to Back"},
			{Token: "quote", Role: "AXButton", Title: "Don’t Save"},
			{Token: "field", Role: "AXTextField", Title: "Send a message", Frame: cu.Rect{X: 110, Y: 300, W: 200, H: 20}},
			{Token: "hint", Role: "AXStaticText", Value: "Send a message", Frame: cu.Rect{X: 112, Y: 302, W: 50, H: 16}},
		},
	}
	click := func(token string) modelAction { return modelAction{Action: "click", ElementToken: token} }
	for _, tc := range []struct {
		name   string
		act    modelAction
		bundle string
		want   bool
	}{
		{"send button", click("send"), mail, true},
		{"mailbox", click("sent"), mail, false},
		{"long button", click("long"), messages, true},
		{"headline", click("news"), safari, false},
		{"short link", click("link"), safari, true},
		{"arrange", click("back"), safari, false},
		{"curly quote", click("quote"), safari, true},
		{"unknown token", click("gone"), safari, false},
		{"calculator", modelAction{Action: "click", ElementToken: "long"}, "com.apple.calculator", false},
		{"point on send", modelAction{Action: "click", X: 40, Y: 40}, mail, true},
		{"point beside it", modelAction{Action: "click", X: 300, Y: 40}, mail, false},
		{"point in zoom", modelAction{Action: "click", X: 40, Y: 40, FromZoom: true}, mail, false},
		{"point on field", modelAction{Action: "click", X: 30, Y: 410}, messages, false},
		{"accessibility delete", modelAction{Action: "click", ElementToken: "sent", AXAction: "AXDelete"}, mail, true},
		{"menu", modelAction{Action: "invoke_menu", MenuPath: []string{"Finder", "Empty Trash…"}}, "com.apple.finder", true},
		{"harmless menu", modelAction{Action: "invoke_menu", MenuPath: []string{"File", "New Window"}}, safari, false},
		{"return in chat", modelAction{Action: "press_key", Key: "Enter"}, messages, true},
		{"new line in chat", modelAction{Action: "press_key", Key: "return", Modifiers: []string{"shift"}}, messages, false},
		{"return in browser", modelAction{Action: "press_key", Key: "return"}, safari, false},
		{"command return", modelAction{Action: "hotkey", Keys: []string{"command", "return"}}, safari, true},
		{"mail send", modelAction{Action: "hotkey", Keys: []string{"cmd+shift+d"}}, mail, true},
		{"finder delete", modelAction{Action: "hotkey", Keys: []string{"cmd", "backspace"}}, "com.apple.finder", true},
		{"editor delete", modelAction{Action: "hotkey", Keys: []string{"cmd", "delete"}}, "com.apple.TextEdit", false},
		{"line sent in chat", modelAction{Action: "type_text", Text: "hi\n"}, messages, true},
		{"line in editor", modelAction{Action: "type_text", Text: "hi\n"}, "com.apple.TextEdit", false},
	} {
		require.Equal(t, tc.want, likelyIrreversible(tc.act, snap, tc.bundle), tc.name)
	}
	require.Contains(t, approvalPreview(mail, modelAction{Action: "click", X: 40, Y: 40, Thought: "next"}, snap), "click • Send\nnext")
	require.Contains(t, approvalPreview(mail, modelAction{Action: "press_key", Key: "return", Modifiers: []string{"cmd"}}, snap), "cmd+return")
}
