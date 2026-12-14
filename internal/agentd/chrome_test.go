package agentd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	chromebundle "manifold/extensions/browser"
	"manifold/internal/agent"
	"manifold/internal/browser"
	"manifold/internal/config"
	"manifold/internal/desktop/ui"
	"manifold/internal/desktopauth"
	"manifold/internal/llm"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
	"manifold/internal/specialists"
	"manifold/internal/tools"
	agenttools "manifold/internal/tools/agents"

	"github.com/stretchr/testify/require"
)

func chromeTestApp(t *testing.T) *app {
	t.Helper()
	db, e := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "lab.sqlite"), MaxOpenConns: 1})
	require.NoError(t, e)
	store := databases.NewSQLiteChatStore(db)
	for _, id := range []string{"A", "B"} {
		_, e = store.EnsureSession(t.Context(), nil, id, "fixture")
		require.NoError(t, e)
		_, e = store.SetSessionProject(t.Context(), nil, id, "project")
		require.NoError(t, e)
	}
	a := &app{cfg: &config.Config{}, chatStore: store, chromeBrowser: browser.NewChrome(t.Context(), db, []string{"https://shop.test"}, true)}
	a.cfg.Browser.Enabled = true
	a.cfg.Browser.Chrome.Enabled = true
	t.Cleanup(func() { a.chromeBrowser.Close(); db.Close() })
	return a
}
func chromeTestRequest(t *testing.T, a *app, chat, method, body string, want int) string {
	t.Helper()
	path := "/api/browser/chrome/connection"
	h := a.chromeConnection
	if chat != "" {
		path = "/api/browser/chrome/session?session_id=" + chat
		h = a.chromeSession
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set(desktopauth.HeaderName, "fixture")
	r.Header.Set("X-Manifold-Browser", "1")
	w := httptest.NewRecorder()
	desktopAccessHandler("fixture", false, http.HandlerFunc(h)).ServeHTTP(w, r)
	require.Equal(t, want, w.Code)
	return w.Body.String()
}
func TestDesktopChrome(t *testing.T) {
	a := chromeTestApp(t)
	r := httptest.NewRequest("POST", "/api/browser/chrome/connection", nil)
	r.Header.Set("X-Manifold-Browser", "1")
	w := httptest.NewRecorder()
	a.chromeConnection(w, r)
	require.Equal(t, 403, w.Code)
	a.cfg.Browser.Chrome.Enabled = false
	chromeTestRequest(t, a, "", "GET", "", 204)
	a.cfg.Browser.Chrome.Enabled = true
	require.JSONEq(t, `{"disconnected":true}`, chromeTestRequest(t, a, "A", "GET", "", 200))
	chromeTestRequest(t, a, "A", "POST", "{}", 409)
	chromeTestRequest(t, a, "", "POST", "{}", 400)
	require.Contains(t, chromeTestRequest(t, a, "", "POST", "", 200), "invitation")
	chromeTestRequest(t, a, "", "POST", "", 409)
	require.NotContains(t, chromeTestRequest(t, a, "", "GET", "", 200), "invitation")
	chromeTestRequest(t, a, "", "DELETE", "", 200)
	a.cfg.Auth.Enabled = true
	chromeTestRequest(t, a, "", "POST", "", 403)
}

// Explicit opt-in only. No connection to a personal profile or external site.
func TestConnectedChromeLive(t *testing.T) { connectedLive(t, false) }
func TestConnectedChromeWide(t *testing.T) { connectedLive(t, true) }
func connectedLive(t *testing.T, wide bool) {
	scope := "https://shop.test"
	if wide {
		scope = browser.ChromeWide
		t.Setenv("MANIFOLD_WIDE_TEST", "1")
	} else {
		t.Setenv("MANIFOLD_WIDE_TEST", "0")
	}
	chrome := os.Getenv("MANIFOLD_TEST_CHROME")
	if chrome == "" {
		t.Skip("requires a dedicated Chrome for Testing executable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	a := chromeTestApp(t)
	if wide {
		a.chromeBrowser.Close()
		db, e := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "wide.sqlite"), MaxOpenConns: 1})
		require.NoError(t, e)
		a.chromeBrowser = browser.NewChrome(t.Context(), db, nil, true)
		t.Cleanup(func() { a.chromeBrowser.Close(); db.Close() })
	}
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/signin" {
			http.SetCookie(w, &http.Cookie{Name: "fixture", Value: "only-the-site-sees-this", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			fmt.Fprint(w, "<h1>Signed in sentinel</h1>")
			return
		}
		cookie, e := r.Cookie("fixture")
		if e != nil || cookie.Value != "only-the-site-sees-this" {
			w.WriteHeader(401)
			return
		}
		hits.Add(1)
		if r.URL.Path == "/feed" {
			fmt.Fprint(w, `<!doctype html><style>article {display:block;height:45vh}nav a{display:block}</style><div id="feed"></div>
 <script>
 const root=document.querySelector("#feed").attachShadow({mode:"open"})
 root.innerHTML="<article hidden><h2>Private hidden item</h2></article>"
 for(let i=1;i<=24;i++){
 root.innerHTML+='<article><h2><a href="/post/'+i+'">Headline '+i+' end</a></h2><time datetime="2026-12-13T09:00:00Z">Today</time></article>'
 }
 root.innerHTML+='<a rel="next" href="/later">Next</a>'
 </script>`)
			return
		}
		if r.URL.Path == "/article" {
			fmt.Fprint(w, `<article><h1>A single article</h1><p>Body text must remain available.</p></article>`)
			return
		}
		if r.URL.Path == "/table" {
			fmt.Fprint(w, `<table><tr><td>Revenue</td><td>123</td></tr></table>`)
			return
		}
		if r.URL.Path == "/long" {
			for i := 0; i < 150; i++ {
				fmt.Fprintf(w, "<p style='height:15vh'>Paragraph %d end</p>", i)
			}
			return
		}

		if r.Host == "news.test" {
			fmt.Fprintf(w, "<h1>News digest %s</h1>", r.URL.Path)
			return
		}
		if r.URL.Path == "/cross" {
			fmt.Fprint(w, `<a href="https://news.test/cross">Daily news</a>`)
			return
		}
		fmt.Fprintf(w, `<h1>Member dashboard %s</h1><a href="/detail">Order details</a><label>Draft<input type="text"></label>`, r.URL.Path)
	}))
	defer server.Close()
	hash := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	root, e := filepath.Abs("../..")
	require.NoError(t, e)
	// Exercise the real settings and chat controls through the desktop proxy.
	// Pass the test-only invitation directly to Chrome through a pipe.
	invitations := make(chan string, 1)
	token, e := desktopauth.GenerateToken()
	require.NoError(t, e)
	routes := http.NewServeMux()
	routes.HandleFunc("/api/browser/chrome/session", a.chromeSession)
	routes.HandleFunc("/api/browser/chrome/connection", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			a.chromeConnection(w, r)
			return
		}
		rec := httptest.NewRecorder()
		a.chromeConnection(rec, r)
		var data struct{ Invitation string }
		if rec.Code == 200 && json.Unmarshal(rec.Body.Bytes(), &data) == nil {
			invitations <- data.Invitation
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
	})
	backend := httptest.NewServer(desktopAccessHandler(token, false, routes))
	defer backend.Close()
	proxy, e := ui.NewHandler(ui.Options{BackendURL: backend.URL, AccessToken: token})
	require.NoError(t, e)
	ui := httptest.NewServer(proxy)
	defer ui.Close()
	front := exec.CommandContext(ctx, "node_modules/.bin/vitest", "run", "tests/chrome-live.spec.ts")
	front.Dir = filepath.Join(root, "web/agentd-ui")
	front.Env = append(os.Environ(), "MANIFOLD_TEST_SETTINGS_URL="+ui.URL, "MANIFOLD_CHROME_FIXTURE=1", "VITE_AGENT_API_BASE_URL=/api")
	front.Stdout = os.Stdout
	front.Stderr = os.Stderr
	require.NoError(t, front.Start())
	uiDone := make(chan error, 1)
	go func() { uiDone <- front.Wait() }()
	var invitation string
	select {
	case invitation = <-invitations:
	case err := <-uiDone:
		t.Fatalf("settings ended early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	dir := t.TempDir()
	installed, installErr := chromebundle.Install(dir)
	require.NoError(t, installErr)
	child := exec.CommandContext(ctx, "node", filepath.Join(root, "extensions/browser/tests/connected.cjs"), chrome, dir, server.Listener.Addr().String(), base64.StdEncoding.EncodeToString(hash[:]))
	child.Dir = root
	child.Env = append(os.Environ(), "MANIFOLD_TEST_EXTENSION="+installed, "HOME="+dir, "TMPDIR="+dir)
	child.Stdin = strings.NewReader(invitation)
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	child.Cancel = func() error { return child.Process.Signal(syscall.SIGTERM) }
	child.WaitDelay = 3 * time.Second
	require.NoError(t, child.Start())
	finished := make(chan error, 1)
	go func() { finished <- child.Wait() }()
	wait := func(fn func() bool) {
		t.Helper()
		for !fn() {
			select {
			case e := <-finished:
				t.Fatalf("Chrome fixture ended early: %v", e)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(60 * time.Millisecond):
			}
		}
	}
	wait(func() bool { return a.chromeBrowser.Status().Connected })
	require.Equal(t, chromebundle.Version(), a.chromeBrowser.Status().ExtensionVersion)
	t.Log("Paired with signed-in fixture")
	tool := browser.BrowserTool{Chrome: a.chromeBrowser}
	arm := func(chat string) (context.Context, func()) {
		chromeTestRequest(t, a, chat, "POST", `{"origin":"`+scope+`","project":"project"}`, 200)
		run, done := browser.StartTurn(ctx, systemUserID, chat, "project", "orchestrator")
		a.chromeBrowser.BindTurn(run)
		return run, done
	}
	require.NoError(t, <-uiDone)
	runA, endA := browser.StartTurn(ctx, systemUserID, "A", "project", "orchestrator")
	a.chromeBrowser.BindTurn(runA)
	defer endA()
	runB, endB := arm("B")
	defer endB()
	var seq atomic.Int32
	call := func(run context.Context, raw string) (browser.Observation, error) {
		if run == runA {
			raw = strings.Replace(raw, `{"action":`, `{"tab":"t2","action":`, 1)
		}
		v, e := tool.Call(browser.WithCall(run, fmt.Sprint(seq.Add(1))), json.RawMessage(raw))
		var obs browser.Observation
		if e != nil {
			return obs, e
		}
		data, _ := json.Marshal(v)
		b, _ := browser.TakeResult(run, data)
		if bytes.Contains(b, []byte("only-the-site")) {
			return obs, fmt.Errorf("cookie exposed")
		}
		return obs, json.Unmarshal(b, &obs)
	}
	open := func(run context.Context, path string) browser.Observation {
		t.Helper()
		obs, e := call(run, `{"action":"chrome_open","url":"https://shop.test/`+path+`"}`)
		require.NoError(t, e)
		require.Contains(t, obs.Text, "Member dashboard /"+path)
		return obs
	}
	first := open(runA, "orders")
	open(runB, "inbox")
	_, e = call(runA, `{"action":"chrome_open","url":"https://shop.test/extra","tab":"t9"}`)
	require.ErrorIs(t, e, browser.Invalid) // duplicate key
	_, e = call(runB, `{"action":"chrome_open","url":"https://shop.test/extra","tab":"t9"}`)
	require.ErrorIs(t, e, browser.TabLimit)
	_, e = call(runB, `{"action":"chrome_follow","ref":"r1","document":"`+first.Document+`"}`)
	require.ErrorIs(t, e, browser.Stale)
	blocked := "https://other.test/"
	if wide {
		blocked = "https://127.0.0.1/"
	}
	_, e = call(runA, `{"action":"chrome_open","url":"`+blocked+`"}`)
	require.ErrorIs(t, e, browser.Denied)
	detail, e := call(runA, `{"action":"chrome_follow","ref":"r1","document":"`+first.Document+`"}`)
	require.NoError(t, e)
	require.Contains(t, detail.Text, "Member dashboard /detail")
	if wide {
		_, err := call(runA, `{"action":"chrome_fill","ref":"r2","document":"`+detail.Document+`","values":["reviewed"]}`)
		require.Error(t, err)
		cross, err := call(runA, `{"action":"chrome_open","url":"https://shop.test/cross"}`)
		require.NoError(t, err)
		news, err := call(runA, `{"action":"chrome_follow","ref":"r1","document":"`+cross.Document+`"}`)
		require.NoError(t, err)
		require.Equal(t, "https://news.test", news.Origin)
		require.Contains(t, news.Text, "News digest /cross")
		open(runA, "detail")
		for _, s := range [][2]string{{"B", "project"}, {"A", "wrong"}} {
			bad, finish := browser.StartTurn(runA, systemUserID, s[0], s[1], "delegated")
			_, err = call(bad, `{"action":"chrome_observe"}`)
			require.ErrorIs(t, err, browser.Denied)
			finish()
		}
	} else {
		changed := make(chan error, 1)
		go func() {
			v, e := call(runA, `{"action":"chrome_fill","ref":"r2","document":"`+detail.Document+`","values":["reviewed"]}`)
			if e == nil && !v.Verified {
				e = fmt.Errorf("draft unverified")
			}
			changed <- e
		}()
		var review *browser.Review
		wait(func() bool {
			review = a.chromeBrowser.Chat().Status(systemUserID, "A", "project").Review
			return review != nil
		})
		require.Equal(t, "Draft", review.Label)
		chromeTestRequest(t, a, "A", "POST", `{"review":"`+review.ID+`","project":"project","accept":true}`, 200)
		require.NoError(t, <-changed)
	}
	endA()
	_, e = call(runA, `{"action":"chrome_observe"}`)
	require.ErrorIs(t, e, browser.Denied)

	for _, scope := range [][3]string{{"A", "other", "orchestrator"}, {"A", "project", "delegated"}, {"unapproved", "project", "orchestrator"}} {
		other, finish := browser.StartTurn(ctx, systemUserID, scope[0], scope[1], scope[2])
		a.chromeBrowser.BindTurn(other)
		_, err := call(other, `{"action":"chrome_observe"}`)
		require.ErrorIs(t, err, browser.Denied)
		finish()
	}
	reg := tools.NewRegistry()
	reg.Register(tool)
	a.specRegistry = specialists.NewRegistry(config.LLMClientConfig{Provider: "openai", OpenAI: config.OpenAIConfig{Model: "fixture"}}, []config.SpecialistConfig{{Name: "basalt-qwen-max", Provider: "openai", Model: "fixture", EnableTools: true, AllowTools: []string{"browser"}}}, nil, reg)
	descriptor, ok := a.describeChatTarget(chatTargetDescribeRequest{Target: chatDispatchTarget{SpecialistName: "basalt-qwen-max"}, SessionID: "A", ProjectID: "project", Owner: systemUserID})
	require.True(t, ok)
	direct := descriptor.Build(ctx)
	require.NoError(t, direct.Err)
	require.Same(t, a.chromeBrowser, direct.Engine.ChromeBrowser)
	require.Equal(t, "basalt-qwen-max", direct.Engine.AgentRole)
	direct.Engine.MaxSteps = 3
	for _, stream := range []bool{false, true} {
		script := &chromeScript{}
		direct.Engine.LLM = script
		if stream {
			_, e = direct.Engine.RunStream(ctx, "Read the member page", nil)
		} else {
			_, e = direct.Engine.Run(ctx, "Read the member page", nil)
		}
		require.NoError(t, e)
		require.True(t, script.sawPage, "direct specialist did not receive the signed-in page")
	}
	// Direct chat access is read-only even when this profile allows reviewed
	// edits for the orchestrator. A concurrent run cannot claim the same grant.
	selected, closeSelected := browser.StartTurn(ctx, systemUserID, "A", "project", "basalt-qwen-max")
	a.chromeBrowser.BindSpecialistTurn(selected)
	snapshot, err := call(selected, `{"action":"chrome_observe","tab":"t2"}`)
	require.NoError(t, err)
	_, err = call(selected, `{"action":"chrome_fill","tab":"t2","document":"`+snapshot.Document+`","ref":"r2","values":["unexpected"]}`)
	require.Error(t, err)
	require.Nil(t, a.chromeBrowser.Chat().Status(systemUserID, "A", "project").Review)
	overlap, closeOverlap := browser.StartTurn(ctx, systemUserID, "A", "project", "another")
	a.chromeBrowser.BindSpecialistTurn(overlap)
	_, err = call(overlap, `{"action":"chrome_observe"}`)
	require.ErrorIs(t, err, browser.Denied)
	closeOverlap()
	readView := func(args string) browser.Observation {
		t.Helper()
		v, err := call(selected, args)
		require.NoError(t, err)
		require.NotNil(t, v.Progress)
		return v
	}
	feed := readView(`{"action":"chrome_open","url":"https://shop.test/feed"}`)
	require.Equal(t, "feed", feed.Progress.Kind)
	require.Equal(t, 20, feed.Progress.Count)
	require.NotEmpty(t, feed.Progress.NextRef)
	require.NotContains(t, feed.Text, "Private hidden item")
	require.Contains(t, feed.Text, "2026-12-13T09:00:00Z")
	for i := 1; i <= 10; i++ {
		require.Contains(t, feed.Text, fmt.Sprintf("Headline %d end", i))
	}
	repeated := readView(`{"action":"chrome_extract"}`)
	require.True(t, repeated.Progress.Unchanged)
	require.Equal(t, feed.Text, repeated.Text)
	scrolled := readView(`{"action":"chrome_scroll","values":["down"],"document":"` + feed.Document + `"}`)
	require.Positive(t, scrolled.Progress.Y)
	require.NotContains(t, scrolled.Text, "Headline 1 end")
	after := readView(`{"action":"chrome_extract"}`)
	require.False(t, after.Progress.Unchanged)
	require.Contains(t, after.Text, "Headline 21 end")
	require.NotContains(t, after.Text, "Headline 1 end")
	readView(`{"action":"chrome_open","url":"https://shop.test/table"}`)
	_, err = call(selected, `{"action":"chrome_scroll","values":["down"],"document":"`+after.Document+`"}`)
	require.ErrorIs(t, err, browser.Stale)
	rows := readView(`{"action":"chrome_extract"}`)
	require.Equal(t, "table", rows.Progress.Kind)
	require.Contains(t, rows.Text, "Revenue")
	single := readView(`{"action":"chrome_open","url":"https://shop.test/article"}`)
	require.Contains(t, single.Text, "Body text must remain available.")
	long := readView(`{"action":"chrome_open","url":"https://shop.test/long"}`)
	require.Contains(t, long.Text, "Paragraph 0 end")
	require.True(t, long.Progress.MoreBelow)
	lower := readView(`{"action":"chrome_scroll","values":["down"]}`)
	require.NotContains(t, lower.Text, "Paragraph 0 end")
	require.False(t, lower.Progress.Unchanged)
	require.True(t, readView(`{"action":"chrome_observe"}`).Progress.Unchanged)
	require.False(t, readView(`{"action":"chrome_observe"}`).Progress.Stop)
	require.True(t, readView(`{"action":"chrome_observe"}`).Progress.Stop)
	_, err = call(selected, `{"action":"chrome_observe"}`)
	require.ErrorContains(t, err, "chrome_no_progress")
	closeSelected()
	_, err = call(selected, `{"action":"chrome_observe"}`)
	require.ErrorIs(t, err, browser.Denied)
	for _, pair := range [][2]string{{"A", "wrong"}, {"unapproved", "project"}} {
		denied, finish := browser.StartTurn(ctx, systemUserID, pair[0], pair[1], "basalt-qwen-max")
		a.chromeBrowser.BindSpecialistTurn(denied)
		_, err := call(denied, `{"action":"chrome_observe"}`)
		require.ErrorIs(t, err, browser.Denied)
		finish()
	}
	provider := &chromeScript{}
	eng := &agent.Engine{ChromeBrowser: a.chromeBrowser, LLM: provider, Tools: reg, MaxSteps: 3, SessionID: "A", ProjectID: "project", UserID: systemUserID, AgentRole: "orchestrator"}
	_, e = eng.Run(ctx, "Read the member page", nil)
	require.NoError(t, e)
	require.True(t, provider.sawPage, "orchestrator should receive the authenticated page")
	require.Equal(t, scope, a.chromeBrowser.Chat().Status(systemUserID, "A", "project").Origin)

	if wide {
		script := &chromeScript{wide: true}
		eng.LLM = script
		eng.Delegator = agenttools.NewDelegator(reg, nil, nil, 6)
		eng.MaxSteps = 6
		_, err := eng.RunStream(tools.WithProvider(ctx, script), "Research both sites and ask the specialist", nil)
		require.NoError(t, err)
		require.True(t, script.complete, "both engines must see both authenticated sites, step %d", script.step)
		t.Log("One chat grant, orchestrator and delegated specialist read shop.test and news.test")
	}
	restrictChromeResearch(eng, chatRunRequest{Prompt: "[connected-chrome-only] verify"})
	eng.LLM = &chromeScript{}
	_, e = eng.RunStream(ctx, "Read the member page again", nil)
	require.NoError(t, e)
	require.True(t, eng.LLM.(*chromeScript).sawPage)
	require.Equal(t, scope, a.chromeBrowser.Chat().Status(systemUserID, "A", "project").Origin)
	runAgain, done := browser.StartTurn(ctx, systemUserID, "A", "project", "orchestrator")
	a.chromeBrowser.BindTurn(runAgain)
	continued, err := call(runAgain, `{"action":"chrome_observe"}`)
	require.NoError(t, err)
	require.Contains(t, continued.Text, "Member dashboard /member")
	defer done()
	miss, err := call(runAgain, `{"action":"chrome_wait","values":["never on fixture"]}`)
	require.NoError(t, err)
	require.Equal(t, false, *miss.WaitMatched)
	require.Contains(t, miss.Text, "Member dashboard")
	hit, err := call(runAgain, `{"action":"chrome_wait","values":["Member dashboard"]}`)
	require.NoError(t, err)
	require.Equal(t, true, *hit.WaitMatched)
	for i := 1; i <= 20; i++ {
		page := open(runAgain, fmt.Sprintf("research/%02d", i))
		require.Equal(t, "t1", page.Tab)
	}
	other, err := call(runAgain, `{"action":"chrome_observe","tab":"t2"}`)
	require.NoError(t, err)
	require.Contains(t, other.Text, "Member dashboard /detail")
	open(runAgain, "another")
	_, err = call(runAgain, `{"action":"chrome_extract","tab":"t2","document":"`+other.Document+`"}`)
	require.NoError(t, err)
	t.Log("20 distinct authenticated pages in one turn, second tab reference still valid")
	require.GreaterOrEqual(t, hits.Load(), int32(4))
	label := a.chromeBrowser.Chat().Status(systemUserID, "A", "project").Group
	require.NotEmpty(t, label)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "inspect"), []byte(label), 0600))
	wait(func() bool { _, e := os.Stat(filepath.Join(dir, "checked")); return e == nil })
	_, e = call(runB, `{"action":"chrome_observe"}`)
	require.ErrorIs(t, e, browser.Stale)
	_, e = call(runAgain, `{"action":"chrome_observe"}`)
	require.ErrorIs(t, e, browser.Stale)
	chromeTestRequest(t, a, "A", "DELETE", "", 200)
	require.Empty(t, a.chromeBrowser.Chat().Status(systemUserID, "A", "project").Origin)
	_, e = call(runAgain, `{"action":"chrome_open","url":"https://shop.test/member"}`)
	require.ErrorIs(t, e, browser.Denied)
	later, finish := browser.StartTurn(ctx, systemUserID, "A", "project", "orchestrator")
	a.chromeBrowser.BindTurn(later)
	_, err = call(later, `{"action":"chrome_open","url":"https://shop.test/member"}`)
	require.ErrorIs(t, err, browser.Denied)
	finish()
	require.NotEmpty(t, a.chromeBrowser.Chat().Status(systemUserID, "B", "project").Origin)
	chromeTestRequest(t, a, "", "DELETE", "", 200)
	_, e = call(runAgain, `{"action":"chrome_observe"}`)
	require.ErrorIs(t, e, browser.Denied)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "finish"), nil, 0600))
	require.NoError(t, <-finished)
}

type chromeScript struct {
	llm.Provider
	requested, sawPage bool
	wide, complete     bool
	step               int
}

func (p *chromeScript) Chat(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	if p.wide {
		p.step++
		call := func(name, args string) (llm.Message, error) {
			return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: fmt.Sprint("check", p.step), Name: name, Args: []byte(args)}}}, nil
		}
		last := msgs[len(msgs)-1].Content
		if strings.Contains(last, "only-the-site") {
			return llm.Message{}, fmt.Errorf("cookie exposed")
		}
		switch p.step {
		case 1, 4:
			return call("browser", `{"action":"chrome_open","url":"https://shop.test/member"}`)
		case 2, 5:
			if strings.Contains(last, "Member dashboard /member") {
				return call("browser", `{"action":"chrome_open","url":"https://news.test/member"}`)
			}
		case 3:
			if strings.Contains(last, "News digest /member") {
				return call("ask_agent", `{"to":"researcher","prompt":"Compare both sites"}`)
			}
		case 6:
			if strings.Contains(last, "News digest /member") {
				return llm.Message{Role: "assistant", Content: "verified both"}, nil
			}
		case 7:
			if strings.Contains(last, "verified both") {
				p.complete = true
				return llm.Message{Role: "assistant", Content: "verified"}, nil
			}
		}
		return llm.Message{}, fmt.Errorf("unexpected fixture step %d: %.170s", p.step, last)
	}
	if !p.requested {
		p.requested = true
		return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "read", Name: "browser", Args: []byte(`{"action":"chrome_open","url":"https://shop.test/member"}`)}}}, nil
	}
	for _, m := range msgs {
		if m.ToolID == "read" && strings.Contains(m.Content, "Member dashboard /member") && !strings.Contains(m.Content, "only-the-site") {
			p.sawPage = true
		}
	}
	return llm.Message{Role: "assistant", Content: "done"}, nil
}

func (p *chromeScript) ChatStream(ctx context.Context, msgs []llm.Message, schema []llm.ToolSchema, model string, h llm.StreamHandler) error {
	msg, e := p.Chat(ctx, msgs, schema, model)
	for _, tc := range msg.ToolCalls {
		h.OnToolCall(tc)
	}
	if msg.Content != "" {
		h.OnDelta(msg.Content)
	}
	return e
}

func TestChromeResearchRestriction(t *testing.T) {
	reg := tools.NewRegistry()
	reg.Register(browser.BrowserTool{})
	eng := &agent.Engine{Tools: reg}
	restrictChromeResearch(eng, chatRunRequest{Prompt: "normal chat"})
	require.Same(t, reg, eng.Tools)
	restrictChromeResearch(eng, chatRunRequest{Prompt: "[connected-chrome-only] research"})
	require.Equal(t, []string{"browser"}, tools.SchemaNames(eng.Tools))
	for _, call := range []struct{ name, raw string }{
		{"web_fetch", "{}"}, {"brave_brave_web_search", "{}"}, {"tool_search", "{}"}, {"browser", `{"action":"chrome_fill"}`}, {"browser", `{"action":"open"}`}, {"browser", `{"action":"safari_count_tabs"}`},
	} {
		_, err := eng.Tools.Dispatch(t.Context(), call.name, json.RawMessage(call.raw))
		require.ErrorIs(t, err, browser.Denied)
	}
}
