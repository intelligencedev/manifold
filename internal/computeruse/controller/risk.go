package controller

import (
	"slices"
	"strings"
	"unicode"

	cu "manifold/internal/computeruse"
)

// riskyPhrases start the names of controls that send, publish, pay or destroy.
var riskyPhrases = []string{
	"send", "schedule send", "sign and send", "submit", "publish", "post", "tweet",
	"delete", "erase", "remove", "discard", "don't save", "trash", "move to trash", "move to bin",
	"empty trash", "empty bin", "uninstall", "deactivate", "revoke", "close account", "unsubscribe",
	"buy", "purchase", "pay", "donate", "transfer", "checkout", "check out", "confirm",
	"place order", "place your order", "order now", "complete purchase", "complete order",
}

// harmlessPhrases start like risky ones but only arrange a drawing.
var harmlessPhrases = []string{"send to back", "send backward"}

// chatApps send what was typed when Return is pressed.
var chatApps = map[string]bool{
	"com.apple.mobilesms":               true,
	"com.tinyspeck.slackmacgap":         true,
	"com.microsoft.teams2":              true,
	"com.hnc.discord":                   true,
	"net.whatsapp.whatsapp":             true,
	"ru.keepcoder.telegram":             true,
	"org.whispersystems.signal-desktop": true,
}

// textRoles hold text. Their names often describe what they are for, such as
// "Send a message", and a click only focuses them.
var textRoles = map[string]bool{"AXTextField": true, "AXTextArea": true, "AXComboBox": true, "AXSearchField": true}

// likelyIrreversible is the host's own look at an action, next to what the
// model says about it. It knows English control names and common shortcuts. It
// can only add an approval, so an action it does not know is left to the model.
func likelyIrreversible(act modelAction, snap cu.WindowSnapshot, bundle string) bool {
	bundle = strings.ToLower(bundle)
	switch act.Action {
	case "click", "double_click":
		if strings.EqualFold(act.AXAction, "delete") || strings.EqualFold(act.AXAction, "AXDelete") {
			return true
		}
		// Its Delete key removes one digit.
		if bundle == "com.apple.calculator" {
			return false
		}
		el, ok := clickedElement(act, snap)
		return ok && riskyElement(el)
	case "invoke_menu":
		return len(act.MenuPath) > 0 && riskyName(act.MenuPath[len(act.MenuPath)-1])
	case "press_key":
		return riskyKeys(append(slices.Clone(act.Modifiers), act.Key), bundle)
	case "hotkey":
		return riskyKeys(append(slices.Clone(act.Modifiers), act.Keys...), bundle)
	case "type_text":
		return chatApps[bundle] && strings.ContainsAny(act.Text, "\r\n")
	}
	return false
}

// clickedElement finds the control by token, or the smallest named one under
// the point. Coordinates in a zoomed picture cannot be placed.
func clickedElement(act modelAction, snap cu.WindowSnapshot) (cu.Element, bool) {
	if token := strings.TrimSpace(act.ElementToken); token != "" {
		for _, e := range snap.Elements {
			if e.Token == token {
				return e, true
			}
		}
		return cu.Element{}, false
	}
	if act.FromZoom {
		return cu.Element{}, false
	}
	pt, ok := cu.ScreenshotToScreen(cu.Point{X: act.X, Y: act.Y}, snap)
	if !ok {
		return cu.Element{}, false
	}
	var best cu.Element
	found := false
	for _, e := range snap.Elements {
		f := e.Frame
		if f.W <= 0 || f.H <= 0 || pt.X < f.X || pt.X >= f.X+f.W || pt.Y < f.Y || pt.Y >= f.Y+f.H {
			continue
		}
		if textRoles[e.Role] {
			return e, true
		}
		if firstNonEmpty(e.Title, e.Label, e.Value) != "" && (!found || f.W*f.H < best.Frame.W*best.Frame.H) {
			best, found = e, true
		}
	}
	return best, found
}

func riskyElement(e cu.Element) bool {
	if textRoles[e.Role] {
		return false
	}
	name := firstNonEmpty(e.Title, e.Label)
	switch e.Role {
	case "AXButton", "AXMenuItem", "AXMenuButton", "AXPopUpButton", "AXToolbarButton":
	default:
		// Longer names here are headlines and list entries, not commands.
		name = firstNonEmpty(name, e.Value)
		if len(strings.Fields(name)) > 4 {
			return false
		}
	}
	return riskyName(name)
}

func riskyName(name string) bool {
	name = strings.ReplaceAll(strings.ToLower(name), "’", "'")
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\''
	}), " ")
	starts := func(phrase string) bool { return name == phrase || strings.HasPrefix(name, phrase+" ") }
	return !slices.ContainsFunc(harmlessPhrases, starts) && slices.ContainsFunc(riskyPhrases, starts)
}

func riskyKeys(keys []string, bundle string) bool {
	held := map[string]bool{}
	for _, k := range keys {
		// A model may also write a shortcut as one word, such as "cmd+return".
		for part := range strings.SplitSeq(strings.ToLower(k), "+") {
			switch part = strings.TrimSpace(part); part {
			case "command", "meta", "super":
				part = "cmd"
			case "enter", "kp_enter", "numpad_enter":
				part = "return"
			case "backspace", "forward_delete", "forwarddelete":
				part = "delete"
			}
			held[part] = true
		}
	}
	switch {
	case held["return"]:
		// Command-Return sends or submits in most apps. Shift-Return is a new line.
		return held["cmd"] || chatApps[bundle] && !held["shift"]
	case held["delete"]:
		return held["cmd"] && (bundle == "com.apple.finder" || bundle == "com.apple.mail")
	case held["d"]:
		return held["cmd"] && held["shift"] && bundle == "com.apple.mail" // Send Message
	}
	return false
}
