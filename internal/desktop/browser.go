package desktop

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var externalHostAllowlist = map[string]struct{}{
	"auth.openai.com": {},
	"claude.ai":       {},
}

// Browser opens vetted OAuth URLs in the user's default browser.
type Browser struct {
	open      func(url string) error
	configDir func() (string, error)
	reveal    func(string)
}

// NewBrowser opens URLs through app.
func NewBrowser(app *application.App) *Browser {
	return &Browser{configDir: os.UserConfigDir, reveal: revealChromeFolder, open: func(url string) error { return app.Browser.OpenURL(url) }}
}

// OpenExternalURL opens an allowlisted HTTPS OAuth URL.
func (b *Browser) OpenExternalURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.User != nil || parsed.Hostname() == "" {
		return fmt.Errorf("desktop: invalid url")
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("desktop: refusing to open non-https url")
	}
	if _, ok := externalHostAllowlist[strings.ToLower(parsed.Hostname())]; !ok {
		return fmt.Errorf("desktop: host %q is not allowed", parsed.Hostname())
	}
	if err := b.open(parsed.String()); err != nil {
		return fmt.Errorf("desktop: open browser: %w", err)
	}
	return nil
}
