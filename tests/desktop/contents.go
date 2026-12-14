package desktop

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"manifold/assets"
	"manifold/internal/profile"
)

// placeholderTitle appears only in the page that stands in for an unbuilt UI.
const placeholderTitle = "Manifold UI placeholder"

var entryScript = regexp.MustCompile(`<script[^>]+src="/(assets/[^"]+\.js)"`)

// chromeFiles are the extension files the app embeds and the macOS bundle
// carries as an archive.
var chromeFiles = []string{"manifest.json", "driver.js", "page.js", "popup.html", "popup.js", "protocol.js", "worker.js"}

func chromeFile(repo, name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(repo, "extensions", "browser", "connected", name))
}

// shippedFiles returns files that a packaged app must carry byte for byte:
// the UI's page and its entry script from the build in repo, every bundled
// skill and the Chrome extension.
func shippedFiles(repo string) (map[string][]byte, error) {
	files := map[string][]byte{}
	dist := filepath.Join(repo, "internal", "webui", "dist")
	page, err := os.ReadFile(filepath.Join(dist, "index.html"))
	if err != nil {
		return nil, fmt.Errorf("read the built UI: %w", err)
	}
	files["UI page"] = page
	script := entryScript.FindSubmatch(page)
	if script == nil {
		return nil, errors.New("the built UI page names no entry script")
	}
	if files["UI script "+string(script[1])], err = os.ReadFile(filepath.Join(dist, filepath.FromSlash(string(script[1])))); err != nil {
		return nil, fmt.Errorf("read the UI entry script: %w", err)
	}
	skills, err := fs.Glob(assets.Skills, "skills/*/SKILL.md")
	if err != nil {
		return nil, err
	}
	if len(skills) == 0 {
		return nil, errors.New("no bundled skill found")
	}
	for _, name := range skills {
		if files[name], err = fs.ReadFile(assets.Skills, name); err != nil {
			return nil, err
		}
	}
	for _, name := range chromeFiles {
		if files["Chrome extension "+name], err = chromeFile(repo, name); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// checkContents reports each file that binary lacks. Go embeds files unchanged,
// so a packaged app contains every one of them as a run of bytes.
func checkContents(binary []byte, files map[string][]byte) error {
	var problems []error
	for name, content := range files {
		if len(content) == 0 {
			problems = append(problems, fmt.Errorf("%s is empty", name))
		} else if !bytes.Contains(binary, content) {
			problems = append(problems, fmt.Errorf("%s is missing or stale", name))
		}
	}
	if bytes.Contains(binary, []byte(placeholderTitle)) {
		problems = append(problems, errors.New("contains the placeholder UI"))
	}
	return errors.Join(problems...)
}

// checkBundle inspects the macOS bundle around executable. Other layouts have
// nothing beside the executable to check.
func checkBundle(repo, executable string) error {
	contents := filepath.Dir(filepath.Dir(executable))
	if filepath.Base(filepath.Dir(executable)) != "MacOS" || !strings.HasSuffix(filepath.Dir(contents), ".app") {
		return nil
	}
	plist, err := os.ReadFile(filepath.Join(contents, "Info.plist"))
	if err != nil {
		return err
	}
	var problems []error
	if !bytes.Contains(plist, []byte("<string>"+filepath.Base(executable)+"</string>")) {
		problems = append(problems, fmt.Errorf("Info.plist does not start %s", filepath.Base(executable)))
	}
	archive, err := zip.OpenReader(filepath.Join(contents, "Resources", "Manifold-for-Chrome.zip"))
	if err != nil {
		return errors.Join(append(problems, fmt.Errorf("Chrome extension archive: %w", err))...)
	}
	defer func() { _ = archive.Close() }()
	if len(archive.File) != len(chromeFiles) {
		problems = append(problems, fmt.Errorf("Chrome extension archive holds %d files, want %d", len(archive.File), len(chromeFiles)))
	}
	for _, name := range chromeFiles {
		want, err := chromeFile(repo, name)
		if err != nil {
			return err
		}
		if got, err := fs.ReadFile(archive, name); err != nil || !bytes.Equal(got, want) {
			problems = append(problems, fmt.Errorf("Chrome extension archive: %s is missing or stale", name))
		}
	}
	return errors.Join(problems...)
}

// startsCleanly runs a release app on the empty home directory and waits until
// it has installed a bundled skill and accepts later launches. It then ends
// the app and checks that the profile is free again.
func startsCleanly(app *exec.Cmd, home string, timeout time.Duration) error {
	skills, err := fs.Glob(assets.Skills, "skills/*/SKILL.md")
	if err != nil || len(skills) == 0 {
		return fmt.Errorf("no bundled skill found: %w", err)
	}
	installed := filepath.Join(home, ".manifold", filepath.FromSlash(skills[0]))
	lockDir := filepath.Join(home, ".manifold", "run")

	app.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	ownProcessGroup(app)
	if err := app.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- app.Wait() }()
	stop := func() {
		_ = killTree(app.Process.Pid)
		<-exited
	}

	deadline := time.Now().Add(timeout)
	for {
		// The app installs skills once it owns the profile, so a claim made
		// after that can only observe the ownership, never win it.
		if _, err := os.Stat(installed); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			lock, err := profile.Claim(ctx, lockDir)
			cancel()
			if err == nil {
				stop()
				return errors.Join(errors.New("the app does not own its profile"), lock.Release())
			}
			if errors.Is(err, profile.ErrRunning) {
				break
			}
		}
		select {
		case err := <-exited:
			log, _ := os.ReadFile(filepath.Join(home, ".manifold", "logs", "manifold.log"))
			return fmt.Errorf("the app exited during startup: %v\n%s", err, log)
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			stop()
			return errors.New("the app did not become ready")
		}
	}

	stop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lock, err := profile.Claim(ctx, lockDir)
	if err != nil {
		return fmt.Errorf("the profile is not free after the app ended: %w", err)
	}
	return lock.Release()
}
