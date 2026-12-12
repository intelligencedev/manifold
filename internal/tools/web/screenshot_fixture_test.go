package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// Opt-in. Never search PATH for an ordinary Chrome or connect to a user's profile.
func TestBackgroundFrameWarmup(t *testing.T) {
	shell := os.Getenv("MANIFOLD_TEST_HEADLESS_SHELL")
	if shell == "" {
		t.Skip("requires an isolated chrome-headless-shell")
	}
	path, err := filepath.EvalSymlinks(shell)
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(path))
	require.Equal(t, "chrome-headless-shell", filepath.Base(path))
	t.Setenv("CHROME_PATH", path)
	var visited atomic.Bool
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/stars" {
			http.NotFound(w, r)
			return
		}
		visited.Store(true)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><style>body{margin:0;background:black;color:white}h1{margin:0;position:absolute;top:10px;left:10px}canvas{opacity:0;transition:opacity 150ms linear}</style>
 <canvas width="640" height="360"></canvas><h1>Fixture</h1><script>
 let c=document.querySelector("canvas"),g=c.getContext("2d"),n=0,seed=42;
 function rnd(){seed=seed*16807%2147483647;return seed/2147483647}
 function draw(){if(++n<10){requestAnimationFrame(draw);return}
 g.fillStyle="white";for(let i=0;i<250;i++)g.fillRect(rnd()*640,rnd()*360,2,2);
 g.fillStyle="#ffca19";g.fillRect(300,170,20,20);
 g.fillStyle="#157efe";g.fillRect(520,270,20,20);c.style.opacity=1}
 requestAnimationFrame(draw)</script>`)
	}))
	defer site.Close()
	// Keep only method names, never protocol payloads.
	var methods sync.Map
	observe := chromedp.WithDebugf(func(format string, args ...any) {
		if format != "-> %s" || len(args) != 1 {
			return
		}
		b, ok := args[0].([]byte)
		if !ok {
			return
		}
		var cmd struct{ Method string }
		if json.Unmarshal(b, &cmd) == nil {
			methods.Store(cmd.Method, true)
		}
	})
	data, err := capturePageScreenshot(t.Context(), screenshotArgs{URL: site.URL + "/stars", Width: 640, Height: 360, WaitSeconds: 2}, observe)
	require.NoError(t, err)
	require.True(t, visited.Load())
	for _, name := range []string{"Page.navigate", "Page.captureScreenshot", "Emulation.setDeviceMetricsOverride"} {
		_, seen := methods.Load(name)
		require.True(t, seen, name)
	}
	for _, name := range []string{"Target.activateTarget", "Page.bringToFront", "Browser.setWindowBounds", "Browser.getWindowForTarget"} {
		_, seen := methods.Load(name)
		require.False(t, seen, name)
	}
	img, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	for _, m := range [][5]int{{310, 180, 255, 202, 25}, {530, 280, 21, 126, 254}} {
		r, g, b, _ := img.At(m[0], m[1]).RGBA()
		for i, c := range []uint32{r, g, b} {
			require.InDelta(t, m[i+2], c>>8, 5)
		}
	}
	white := 0
	for x := 10; x < 135; x++ {
		for y := 10; y < 50; y++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if min(r, g, b) > 0xf000 {
				white++
			}
		}
	}
	require.Greater(t, white, 100)
}
