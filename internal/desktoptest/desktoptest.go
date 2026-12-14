// Package desktoptest prepares the instrumented desktop build used by the
// native tests in tests/desktop. Only files behind the desktoptest build tag
// may import it, so release builds contain none of it.
package desktoptest

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const (
	// ScenarioEnv names the fixture to run.
	ScenarioEnv = "MANIFOLD_TEST_SCENARIO"
	// RootEnv is the temporary directory that holds all of the fixture's state.
	RootEnv = "MANIFOLD_TEST_ROOT"
	// ProviderEnv is the loopback URL of the driver's scripted model provider.
	ProviderEnv = "MANIFOLD_TEST_PROVIDER"

	// RootPrefix starts the name of every fixture root, directly under the
	// system's temporary directory.
	RootPrefix = "manifold-desktop-test-"
	// InstanceID keeps the test app apart from an installed Manifold.
	InstanceID = "com.intelligence.manifold.desktoptest"

	// FirstRun starts with an empty profile and must show setup.
	FirstRun = "first-run"
	// Chat starts with the scripted provider configured and must show chat.
	Chat = "chat"
	// Delegation adds a scripted specialist for the private chat contract.
	Delegation = "delegation"
	// Recovery starts with settings this version refuses, so the app cannot
	// start and must say why.
	Recovery = "recovery"

	// Model is the only model the scripted provider serves.
	Model = "scripted-model"

	coreFoundationHomeEnv = "CFFIXED_USER_HOME"
)

// scenarios maps each allowed scenario to the configuration it starts with.
var scenarios = map[string]func(provider string) (string, error){
	FirstRun: func(string) (string, error) { return "", nil },
	Chat:     scriptedProviderConfig,
	Delegation: func(endpoint string) (string, error) {
		cfg, err := scriptedProviderConfig(endpoint)
		if err != nil {
			return "", err
		}
		return cfg + fmt.Sprintf(`specialists:
  - name: editor
    provider: local
    baseURL: %q
    model: scripted-editor
    api: completions
    enableTools: false
    system: Edit the supplied text.
`, endpoint), nil
	},
	Recovery: func(string) (string, error) { return retiredStorageConfig, nil },
}

// retiredStorageConfig names an external database. The app refuses it before
// it opens anything, and nothing listens at that address.
const retiredStorageConfig = `databases:
  chat:
    backend: postgres
    dsn: "postgres://127.0.0.1:9/retired"
`

// inheritedEnv lists what the app needs from the machine. Everything else is
// dropped, so no ambient credential or Manifold setting reaches a fixture.
var inheritedEnv = []string{
	"PATH", "TMPDIR", "LANG", "LC_ALL", "USER", "LOGNAME",
	"__CFBundleIdentifier", "XPC_SERVICE_NAME", "XPC_FLAGS",
	"ComSpec", "PATHEXT", "ProgramData", "ProgramFiles", "ProgramFiles(x86)",
	"SystemDrive", "SystemRoot", "TEMP", "TMP", "USERNAME", "windir",
	"DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR",
}

// Home returns the home directory of the fixture at root.
func Home(root string) string { return filepath.Join(root, "home") }

// Environ returns the environment that launches the test app on a fixture.
func Environ(scenario, root, provider string) []string {
	env := []string{
		ScenarioEnv + "=" + scenario,
		RootEnv + "=" + root,
		ProviderEnv + "=" + provider,
		// Core Foundation reads this once, before Prepare could set it.
		coreFoundationHomeEnv + "=" + Home(root),
	}
	for _, name := range inheritedEnv {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// Prepare points the process at the fixture its environment selects. It
// rejects anything but a known scenario under a temporary root, and does so
// before writing a file.
func Prepare() error {
	scenario, root, provider := os.Getenv(ScenarioEnv), os.Getenv(RootEnv), os.Getenv(ProviderEnv)
	configure, ok := scenarios[scenario]
	if !ok {
		return fmt.Errorf("%s=%q is not one of %s", ScenarioEnv, scenario,
			strings.Join(slices.Sorted(maps.Keys(scenarios)), ", "))
	}
	if err := checkRoot(root); err != nil {
		return err
	}
	home := Home(root)
	if runtime.GOOS == "darwin" && os.Getenv(coreFoundationHomeEnv) != home {
		return fmt.Errorf("%s must be %q, or WebKit would write to the real profile", coreFoundationHomeEnv, home)
	}
	config, err := configure(provider)
	if err != nil {
		return err
	}
	if err := isolate(home); err != nil {
		return err
	}
	return seedConfig(filepath.Join(home, ".manifold"), config)
}

func checkRoot(root string) error {
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return fmt.Errorf("resolve temporary directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("%s: %w", RootEnv, err)
	}
	if !filepath.IsAbs(root) || filepath.Dir(resolved) != temp || !strings.HasPrefix(filepath.Base(resolved), RootPrefix) {
		return fmt.Errorf("%s=%q is not a %s* directory in %s", RootEnv, root, RootPrefix, temp)
	}
	return nil
}

// PrepareHome creates the disposable directories shared by release startup
// checks and native tests. Return only the machine variables required for
// startup so no developer settings or credentials reach either app.
func PrepareHome(home string) (map[string]string, error) {
	if !filepath.IsAbs(home) {
		return nil, errors.New("a temporary home must be absolute")
	}
	env := map[string]string{
		"HOME":                      home,
		coreFoundationHomeEnv:       home,
		"USERPROFILE":               home,
		"WEBVIEW2_USER_DATA_FOLDER": filepath.Join(home, "webview"),
		"APPDATA":                   filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA":              filepath.Join(home, "AppData", "Local"),
	}
	for _, name := range inheritedEnv {
		if value, ok := os.LookupEnv(name); ok {
			env[name] = value
		}
	}
	// The working directory is searched for configuration files.
	work := filepath.Join(home, "work")
	for _, dir := range []string{work, env["APPDATA"], env["LOCALAPPDATA"], filepath.Join(home, ".manifold")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	return env, nil
}

func isolate(home string) error {
	env, err := PrepareHome(home)
	if err != nil {
		return err
	}
	work := filepath.Join(home, "work")
	if err := os.Chdir(work); err != nil {
		return err
	}
	os.Clearenv()
	for name, value := range env {
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	return nil
}

// seedConfig installs the scenario's configuration once. Later launches of the
// same fixture keep whatever the app has saved since.
func seedConfig(dir, config string) (err error) {
	if config == "" {
		return nil
	}
	temp, err := os.CreateTemp(dir, ".seed-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(temp.Name())) }()
	_, writeErr := temp.WriteString(config)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return err
	}
	if err := os.Link(temp.Name(), filepath.Join(dir, "config.yaml")); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

func scriptedProviderConfig(provider string) (string, error) {
	endpoint, err := url.Parse(provider)
	if err != nil {
		return "", fmt.Errorf("%s: %w", ProviderEnv, err)
	}
	if ip := net.ParseIP(endpoint.Hostname()); endpoint.Scheme != "http" || ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("%s=%q is not an http loopback address", ProviderEnv, provider)
	}
	return fmt.Sprintf(`llm_client:
  provider: local
  openai:
    baseURL: %q
    model: %q
    api: completions
`, endpoint.String(), Model), nil
}
