package desktop

import (
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/desktoptest"
)

// nativeEnv opts in to tests that open windows and take keyboard focus. Once
// set, anything that prevents a run is a failure, never a skip.
const nativeEnv = "MANIFOLD_DESKTOP_NATIVE"

// testExecutable is the instrumented app, built once by TestNative.
func nativeApp(t *testing.T) (driver, string) {
	t.Helper()
	if os.Getenv(nativeEnv) == "" {
		t.Skipf("set %s=1 to drive the compiled app in this desktop session", nativeEnv)
	}
	d := newDriver()
	require.NoError(t, d.ready())
	executable, err := buildTestApp(repoRoot(t), t.TempDir())
	require.NoError(t, err)
	return d, executable
}

func TestNative(t *testing.T) {
	d, executable := nativeApp(t)
	before := realProfile(t)

	start := func(t *testing.T, scenario string, p *provider) *app {
		a, err := launch(d, executable, scenario, p.endpoint(), fixtureRoot(t), t.ArtifactDir())
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, a.cleanUp()) })
		return a
	}

	t.Run("first run shows setup", func(t *testing.T) {
		p := newProvider()
		t.Cleanup(p.Close)
		a := start(t, desktoptest.FirstRun, p)
		require.NoError(t, a.waitFor(Heading, "Welcome", readyTimeout))
		require.NoError(t, a.waitFor(Select, "Provider", time.Second))
		require.NoError(t, a.quit())
	})

	t.Run("chat answers and survives a restart", func(t *testing.T) {
		p := newProvider()
		t.Cleanup(p.Close)
		a := start(t, desktoptest.Chat, p)
		require.NoError(t, a.waitFor(TextBox, "Message", readyTimeout))
		require.NoError(t, a.write("Message", "Hello from the native driver", readyTimeout))
		require.NoError(t, a.press(Button, "Send message", 5*time.Second))
		require.NoError(t, a.waitFor(Text, scriptedReply, readyTimeout))
		require.NoError(t, a.quit())
		assert.Positive(t, p.served())

		again, err := launch(d, executable, desktoptest.Chat, p.endpoint(), a.root, t.TempDir())
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, again.cleanUp()) })
		require.NoError(t, again.waitFor(TextBox, "Message", readyTimeout))
		require.NoError(t, again.quit())
	})

	t.Run("model verification and disconnect survive quit", func(t *testing.T) {
		p := newProvider()
		t.Cleanup(p.Close)
		a := start(t, desktoptest.Chat, p)
		require.NoError(t, a.waitFor(TextBox, "Message", readyTimeout))
		require.NoError(t, a.press(Link, "Settings", readyTimeout))
		require.NoError(t, a.press(Button, "Models", readyTimeout))
		require.NoError(t, a.press(Button, "Connect a provider", readyTimeout))
		require.NoError(t, a.waitFor(Heading, "Change provider", readyTimeout))
		require.NoError(t, a.write("Base URL", p.endpoint(), readyTimeout))
		require.NoError(t, a.write("Model", desktoptest.Model, readyTimeout))
		require.NoError(t, a.press(Button, "Verify and save", readyTimeout))
		require.NoError(t, a.press(Button, "Start chat", readyTimeout))
		require.NoError(t, a.write("Message", "Synthetic verification", readyTimeout))
		require.NoError(t, a.press(Button, "Send message", readyTimeout))
		require.NoError(t, a.waitFor(Text, scriptedReply, readyTimeout))
		require.NoError(t, a.quit())

		restart := func() *app {
			next, err := launch(d, executable, desktoptest.Chat, p.endpoint(), a.root, t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, next.cleanUp()) })
			return next
		}
		next := restart()
		require.NoError(t, next.waitFor(TextBox, "Message", readyTimeout))
		require.NoError(t, next.press(Link, "Settings", readyTimeout))
		require.NoError(t, next.press(Button, "Models", readyTimeout))
		require.NoError(t, next.press(Button, "Disconnect on quit", readyTimeout))
		require.NoError(t, next.press(Button, "Confirm disconnect", readyTimeout))
		require.NoError(t, next.waitFor(Text, "Disconnect scheduled", readyTimeout))
		require.NoError(t, next.quit())

		last := restart()
		require.NoError(t, last.waitFor(Heading, "Welcome", readyTimeout))
		require.NoError(t, last.quit())
	})

	t.Run("local controls do not require inference or a browser connection", func(t *testing.T) {
		p := newProvider()
		t.Cleanup(p.Close)
		a := start(t, desktoptest.Chat, p)
		require.NoError(t, a.waitFor(TextBox, "Message", readyTimeout))
		require.NoError(t, a.press(Link, "Settings", readyTimeout))
		require.NoError(t, a.press(Button, "Workspace & data", readyTimeout))
		require.NoError(t, a.waitFor(Heading, "Earlier desktop settings", readyTimeout))
		require.NoError(t, a.press(Button, "Keep these limits", readyTimeout))
		require.NoError(t, a.press(Button, "Save settings", readyTimeout))
		require.NoError(t, a.waitFor(Text, "Chrome and execution limits saved. An encrypted copy of the earlier settings is stored in this profile.", readyTimeout))
		require.NoError(t, a.press(Button, "Check Storage", readyTimeout))
		require.NoError(t, a.waitFor(Text, "Active profile", readyTimeout))
		for _, section := range []struct{ button, heading string }{
			{"Diagnostics", "Local history"},
			{"Timeouts & Safety", "Agent limits and sandbox"},
			{"Browser", "Browser restrictions"},
		} {
			require.NoError(t, a.press(Button, section.button, readyTimeout))
			require.NoError(t, a.waitFor(Heading, section.heading, readyTimeout))
		}
		require.NoError(t, a.waitFor(Heading, "Safari profile", readyTimeout))
		require.NoError(t, a.waitFor(Heading, "Chrome pairing on next launch", readyTimeout))
		for _, view := range []struct{ link, role, name string }{
			{"Projects", Button, "Mount folder"},
			{"Specialists", Heading, "Specialists & Teams"},
			{"Pulse", Heading, "Scheduled tasks"},
			{"MASS", Heading, "MASS studies"},
			{"Flow", Button, "Import template"},
			{"Code QA", Button, "New run"},
			{"Beliefs", Heading, "Belief operations"},
		} {
			require.NoError(t, a.press(Link, view.link, readyTimeout))
			require.NoError(t, a.waitFor(view.role, view.name, readyTimeout))
		}
		require.NoError(t, a.quit())
		require.Zero(t, p.served())
	})

	t.Run("a specialist answers without host discovery", func(t *testing.T) {
		p := newProvider(step{Delegate: true}, step{Text: "editor response"}, step{Text: scriptedReply})
		t.Cleanup(p.Close)
		a := start(t, desktoptest.Delegation, p)
		require.NoError(t, a.waitFor(TextBox, "Message", readyTimeout))
		assertPrivateProfile(t, desktoptest.Home(a.root))
		path := filepath.Join(desktoptest.Home(a.root), ".manifold", "desktop-api.json")
		require.NoFileExists(t, path)
		require.NoError(t, a.write("Message", "Edit my draft", readyTimeout))
		require.NoError(t, a.press(Button, "Send message", 5*time.Second))
		require.NoError(t, a.waitFor(Text, scriptedReply, readyTimeout))
		require.True(t, p.delegated(), "editor reply was not returned to the parent")
		require.NoFileExists(t, path)
		require.NoError(t, a.quit())
	})

	t.Run("a failed start explains itself and checks storage", func(t *testing.T) {
		p := newProvider()
		t.Cleanup(p.Close)
		a := start(t, desktoptest.Recovery, p)
		require.NoError(t, a.waitFor(Text, "Manifold could not start", readyTimeout))
		require.NoError(t, a.waitFor(Text, "external database", time.Second))
		require.NoError(t, a.press(Button, "Check Storage", 5*time.Second))
		require.NoError(t, a.waitFor(Text, "There is no database", 5*time.Second))
		require.NoError(t, a.press(Button, "Back", 5*time.Second))
		require.NoError(t, a.waitFor(Text, "Manifold could not start", 5*time.Second))
		require.NoError(t, a.leave("press Quit", func() error { return a.driver.press(a.report.PID, Button, "Quit") }))
		assert.NoFileExists(t, filepath.Join(desktoptest.Home(a.root), ".manifold", "manifold.db"), "a refused profile must stay untouched")
	})

	t.Run("a timeout leaves evidence", func(t *testing.T) {
		p := newProvider()
		t.Cleanup(p.Close)
		a := start(t, desktoptest.FirstRun, p)
		require.NoError(t, a.waitFor(Heading, "Welcome", readyTimeout))
		require.ErrorContains(t, a.waitFor(Button, "No such button", time.Second), "not done within 1s")
		assert.FileExists(t, filepath.Join(a.evidence, "see-button-no-such-button.png"))
		assert.FileExists(t, filepath.Join(a.evidence, "see-button-no-such-button.controls.json"))
	})

	assert.Equal(t, before, realProfile(t), "the signed-in user's own profile changed")
}

type fileState struct {
	size     int64
	modified time.Time
}

// realProfile records when the files every launch writes last changed in the
// signed-in user's own profile. It never reads their contents. The lookup
// ignores HOME so that an isolated test run still checks the real one.
func realProfile(t *testing.T) map[string]fileState {
	t.Helper()
	account, err := user.Current()
	require.NoError(t, err)
	states := map[string]fileState{}
	for _, path := range []string{
		".manifold/config.yaml",
		".manifold/credentials.json",
		".manifold/secret.key",
		".manifold/desktop-api.json",
		".manifold/run/desktop.lock",
		"Library/Application Support/Manifold/window-state.json",
		"Library/WebKit/" + desktoptest.InstanceID,
		"AppData/Roaming/Manifold/window-state.json",
	} {
		info, err := os.Stat(filepath.Join(account.HomeDir, filepath.FromSlash(path)))
		if err != nil {
			require.ErrorIs(t, err, fs.ErrNotExist)
			continue
		}
		states[path] = fileState{info.Size(), info.ModTime()}
	}
	return states
}
