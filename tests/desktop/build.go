package desktop

import (
	"bytes"
	"debug/buildinfo"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"manifold/internal/desktoptest"
)

const (
	// releaseTags are the Go tags the packaging scripts use.
	releaseTags = "forge,production"
	testTag     = "desktoptest"
	mainPackage = "./cmd/manifold-desktop"
	testAppName = "Manifold Test"
)

// buildTestApp compiles the instrumented app into dir and returns the
// executable to launch. On macOS that executable sits in a signed bundle with
// its own identifier, so the system never confuses it with an installed app.
func buildTestApp(repo, dir string) (string, error) {
	if _, err := os.Stat(filepath.Join(repo, "internal", "webui", "dist", "index.html")); err != nil {
		return "", fmt.Errorf("build the frontend first with `make frontend`: %w", err)
	}
	executable := filepath.Join(dir, testAppName)
	var bundle string
	args := []string{"build", "-trimpath", "-tags", releaseTags + "," + testTag}
	env := os.Environ()
	switch runtime.GOOS {
	case "darwin":
		bundle = filepath.Join(dir, testAppName+".app")
		executable = filepath.Join(bundle, "Contents", "MacOS", testAppName)
		env = append(env, "CGO_LDFLAGS="+os.Getenv("CGO_LDFLAGS")+" -framework UniformTypeIdentifiers")
	case "windows":
		executable += ".exe"
		args = append(args, "-ldflags", "-H windowsgui")
	}
	build := exec.Command("go", append(args, "-o", executable, mainPackage)...)
	build.Dir, build.Env = repo, env
	if output, err := build.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build the test app: %w\n%s", err, output)
	}
	if bundle == "" {
		return executable, nil
	}
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), infoPlist(), 0o600); err != nil {
		return "", err
	}
	if output, err := exec.Command("codesign", "--force", "--sign", "-", bundle).CombinedOutput(); err != nil {
		return "", fmt.Errorf("sign the test app: %w\n%s", err, output)
	}
	return executable, nil
}

func infoPlist() []byte {
	var plist bytes.Buffer
	plist.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict>`)
	for _, entry := range [][2]string{
		{"CFBundlePackageType", "APPL"},
		{"CFBundleName", testAppName},
		{"CFBundleExecutable", testAppName},
		{"CFBundleIdentifier", desktoptest.InstanceID},
		{"CFBundleVersion", "0"},
		{"CFBundleShortVersionString", "0"},
		{"LSMinimumSystemVersion", "11.0"},
	} {
		plist.WriteString("<key>" + entry[0] + "</key><string>")
		_ = xml.EscapeText(&plist, []byte(entry[1]))
		plist.WriteString("</string>")
	}
	plist.WriteString("<key>NSHighResolutionCapable</key><true/></dict></plist>\n")
	return plist.Bytes()
}

// checkRelease reports every trace of the test build in a compiled app, and a
// build that the packaging scripts would not have produced.
func checkRelease(executable string) error {
	var problems []error
	info, err := buildinfo.ReadFile(executable)
	if err != nil {
		return fmt.Errorf("read build information: %w", err)
	}
	tags := ""
	for _, setting := range info.Settings {
		if setting.Key == "-tags" {
			tags = setting.Value
		}
	}
	if slices.Contains(strings.Split(tags, ","), testTag) {
		problems = append(problems, fmt.Errorf("built with -tags %s", tags))
	}
	if !slices.Contains(strings.Split(tags, ","), "production") {
		problems = append(problems, fmt.Errorf("built with -tags %q, without production", tags))
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		return err
	}
	for _, marker := range []string{desktoptest.ScenarioEnv, desktoptest.RootEnv, desktoptest.ProviderEnv, desktoptest.InstanceID} {
		if bytes.Contains(binary, []byte(marker)) {
			problems = append(problems, fmt.Errorf("contains %q", marker))
		}
	}
	return errors.Join(problems...)
}
