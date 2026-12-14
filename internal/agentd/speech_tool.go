package agentd

import (
	"context"
	"sync/atomic"

	"manifold/internal/sandbox"
	"manifold/internal/tools/tts"
)

// Discovery indexes tools before the app shell exists. Bind once at shell
// construction. No request may fall back to an earlier provider configuration.
type speechBinding struct {
	app atomic.Pointer[app]
}

func (b *speechBinding) render(ctx context.Context, text, model, voice string, write func(int, []byte) error) error {
	a := b.app.Load()
	if a == nil {
		return errSpeechConfig
	}
	user := int64(systemUserID)
	if a.cfg.Auth.Enabled {
		var ok bool
		user, ok = sandbox.UserIDFromContext(ctx)
		if !ok {
			return errSpeechConfig
		}
	}
	speech := a.speechConfig()
	if model != "" {
		speech.Model = model
	}
	return a.renderSpeech(ctx, user, ttsRequest{Text: text, Voice: voice}, speech, write)
}

func (b *speechBinding) tool(workdir string) *tts.Tool { return tts.NewRenderer(workdir, b.render) }
