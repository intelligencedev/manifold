package desktop

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var externalHostAllowlist = map[string]struct{}{
	"auth.openai.com": {},
	"claude.ai":       {},
}

// Browser opens vetted OAuth URLs in the user's default browser.
type Browser struct{ ctx context.Context }

func NewBrowser() *Browser { return &Browser{} }

func (b *Browser) Startup(ctx context.Context) { b.ctx = ctx }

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
	if b.ctx == nil {
		return fmt.Errorf("desktop: browser not initialised")
	}
	runtime.BrowserOpenURL(b.ctx, parsed.String())
	return nil
}
