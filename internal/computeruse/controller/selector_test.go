package controller

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cu "manifold/internal/computeruse"

	"github.com/stretchr/testify/require"
)

func TestSelectorPreviewCoordinates(t *testing.T) {
	t.Parallel()
	snap := cu.WindowSnapshot{Elements: []cu.Element{{Token: "a", Frame: cu.Rect{X: 100, Y: 50, W: 20, H: 40}}}}
	pt, ok := elementCenter(snap, "a")
	require.True(t, ok)
	require.Equal(t, cu.Point{X: 110, Y: 70}, pt)
	_, ok = elementCenter(snap, "missing")
	require.False(t, ok)
}

func TestSelectorCandidates(t *testing.T) {
	t.Parallel()
	s := cu.WindowSnapshot{Elements: []cu.Element{
		{Token: "ok", Role: "AXButton", Title: "Next"},
		{Token: "ok", Role: "AXButton", Title: "Next"},
		{Token: "hidden", Hidden: true, Title: "hidden"},
		{Token: "password", Role: "AXSecureTextField", Value: "private"},
		{Token: "none", Title: "reserved"},
		{Title: "no token"},
	}}
	cs, why := extractCandidates(s)
	require.Empty(t, why)
	require.Equal(t, []candidate{{"ok", "AXButton: Next"}}, cs)
	for i := range maxSelectorCandidates {
		s.Elements = append(s.Elements, cu.Element{Role: "AXButton", Token: fmt.Sprint(i)})
	}
	_, why = extractCandidates(s)
	require.Equal(t, "too_many_candidates", why)
	for _, tc := range []struct {
		snap cu.WindowSnapshot
		why  string
	}{
		{cu.WindowSnapshot{Truncated: true}, "truncated"}, {cu.WindowSnapshot{Degraded: true}, "degraded"}, {cu.WindowSnapshot{}, "no_candidates"},
	} {
		_, why = extractCandidates(tc.snap)
		require.Equal(t, tc.why, why)
	}
}

func TestSelectorSeparatesReadoutsFromClickTargets(t *testing.T) {
	t.Parallel()
	snap := cu.WindowSnapshot{Elements: []cu.Element{
		{Role: "AXStaticText", Label: "Edit field", Value: "7 + 5", Token: "display"},
		{Role: "AXStaticText", Label: "secret", Value: "hidden", Hidden: true},
		{Role: "AXStaticText", Label: "secret", Value: "secure", Secure: true},
		{Role: "AXTextField", Label: "secret", Value: "editable", Token: "entry"},
		{Role: "AXButton", Subrole: "AXCloseButton", Token: "close"},
		{Role: "AXButton", Label: "Equals", Token: "current:4"},
	}}
	for i := range maxSelectorCandidates {
		snap.Elements = append(snap.Elements, cu.Element{Role: "AXGroup", Label: "container", Token: fmt.Sprint(i)})
	}
	cs, why := extractCandidates(snap)
	require.Empty(t, why)
	require.Equal(t, []candidate{{"current:4", "AXButton: Equals"}}, cs)
	require.Equal(t, "Display \"Edit field\" = \"7 + 5\"\n", selectorReadout(snap))
	observation := formatObservation(snap, "calculate", false, 1, nil, "")
	require.Contains(t, observation, "current:4")
	require.NotContains(t, observation, "secret")
}

func TestSelectorThresholds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		intent, token string
		ic, tc        float64
		why           string
	}{
		{"click_element", "a", .8, .75, ""}, {"click_element", "a", .799, .9, "low_confidence"}, {"click_element", "a", 1, .749, "low_confidence"},
		{"click_element", "none", 1, 1, "invalid_target"}, {"click_element", "other", 1, 1, "invalid_target"}, {"done", "none", 1, 1, "done"}, {"type_text", "a", 1, 1, "unknown_intent"},
	} {
		r := selectorResult{Intent: tc.intent, TargetToken: tc.token, IntentConf: tc.ic, TargetConf: tc.tc, IrreversibleProb: .5}
		act := r.resolve([]candidate{{"a", "Send"}})
		require.Equal(t, tc.why, r.FallbackReason)
		require.Equal(t, tc.why == "", act.Irreversible)
		require.Equal(t, tc.why == "", act.Action == "click")
	}
}

func TestSelectorTransport(t *testing.T) {
	cu.ResetRuntimeFlags()
	t.Cleanup(cu.ResetRuntimeFlags)
	for _, proto := range []string{"openai", "systemone", "offline", "malformed"} {
		t.Run(proto, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				body, _ := io.ReadAll(r.Body)
				for _, want := range []string{"Goal", "intent", "target", "irreversible", "AXButton", "step-2"} {
					if !strings.Contains(string(body), want) {
						t.Errorf("missing %s", want)
					}
				}
				if strings.Contains(string(body), "step-1") || strings.Contains(string(body), "image_url") {
					t.Error("unexpected history or screenshot")
				}
				switch proto {
				case "openai":
					fmt.Fprint(w, `{"model":"m","answers":[{"name":"intent","type":"choice","choice":"click_element","confidence":1},{"name":"target","type":"choice","choice":"s:2","confidence":1},{"name":"irreversible","type":"predicate","probability":0.5}]}`)
				case "systemone":
					fmt.Fprint(w, `{"model":"m","answers":{"intent":{"type":"choice","choice":"click_element","confidence":1,"probabilities":{"click_element":1}},"target":{"type":"choice","choice":"s:2","confidence":1,"probabilities":{"s:2":1}},"irreversible":{"type":"noul","noul":0.5}}}`)
				case "offline":
					http.Error(w, "offline", 503)
				default:
					fmt.Fprint(w, "{")
				}
			}))
			defer server.Close()
			p := "systemone"
			if proto == "openai" {
				p = proto
			}
			routes := Routes{Selector: server.URL, SelectorModel: "m", SelectorProtocol: p}
			cu.ApplyRuntimeFlags(cu.Settings{DecisionsShadow: true})
			_, shadow, strategy, _ := desktopSelector(routes, "chat", time.Now().Add(time.Minute))
			require.True(t, shadow)
			require.Equal(t, "vision_v2", strategy)
			cu.ApplyRuntimeFlags(cu.Settings{DecisionsFirst: true, DecisionsShadow: true})
			sel, shadow, strategy, _ := desktopSelector(routes, "chat", time.Now().Add(time.Minute))
			require.False(t, shadow)
			require.Equal(t, "hybrid_v2", strategy)
			in := selectorInput{goal: "Goal", candidates: []candidate{{"s:2", "AXButton"}}}
			for i := range 7 {
				in.recent = append(in.recent, stepRecord{action: fmt.Sprintf("step-%d", i+1)})
			}
			res, err := sel.Select(t.Context(), in)
			require.EqualValues(t, 1, calls.Load())
			if proto == "offline" || proto == "malformed" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.True(t, res.resolve(in.candidates).Irreversible)
		})
	}
}

type scriptedSelector func(context.Context, selectorInput) (selectorResult, error)

func (s scriptedSelector) Select(ctx context.Context, in selectorInput) (selectorResult, error) {
	return s(ctx, in)
}

func TestSafariCrowdedPageLinks(t *testing.T) {
	t.Parallel()
	s := cu.WindowSnapshot{
		Target:  cu.Target{PID: 12, Window: 4, Bundle: "com.apple.Safari"},
		Windows: []cu.WindowInfo{{PID: 12, ID: 3, Bounds: cu.Rect{W: 900, H: 900}}, {PID: 12, ID: 4, Bounds: cu.Rect{X: 100, Y: 100, W: 600, H: 400}}},
	}
	for i := range maxSelectorCandidates + 1 {
		s.Elements = append(s.Elements, cu.Element{Role: "AXButton", Token: fmt.Sprint(i)})
	}
	link := cu.Element{Role: "AXLink", Token: "page", Label: "Domains", Frame: cu.Rect{X: 115, Y: 220, W: 90, H: 20}}
	s.Elements = append(s.Elements, link, link)
	off := link
	off.Token = "outside"
	off.Frame.Y = 501
	s.Elements = append(s.Elements, off)
	off.Token = "secret"
	off.Frame = link.Frame
	off.Secure = true
	s.Elements = append(s.Elements, off)
	cs, reason := extractCandidates(s)
	require.Empty(t, reason)
	require.Len(t, cs, 1)
	require.Equal(t, "page", cs[0].token)
	s.Truncated = true
	_, reason = extractCandidates(s)
	require.Equal(t, "truncated", reason)
	s.Truncated = false
	s.Degraded = true
	_, reason = extractCandidates(s)
	require.Equal(t, "degraded", reason)
	s.Degraded = false
	for i := range maxSelectorCandidates {
		link.Token = fmt.Sprintf("link%d", i)
		s.Elements = append(s.Elements, link)
	}
	_, reason = extractCandidates(s)
	require.Equal(t, "too_many_candidates", reason)
}
