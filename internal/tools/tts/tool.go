package tts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"manifold/internal/sandbox"
)

// Render writes mono PCM16 chunks synchronously. The caller owns cancellation.
type Render func(ctx context.Context, text, model, voice string, write func(int, []byte) error) error

type Tool struct {
	dir    string
	render Render
}

func NewRenderer(dir string, render Render) *Tool { return &Tool{dir: dir, render: render} }
func (t *Tool) Name() string                      { return "text_to_speech" }
func (t *Tool) JSONSchema() map[string]any {
	return map[string]any{
		"description": "Create a WAV file in the current project using the configured speech engine.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text":   map[string]any{"type": "string", "description": "Text to synthesize"},
				"model":  map[string]any{"type": "string", "description": "Provider model (optional)"},
				"voice":  map[string]any{"type": "string", "description": "Voice name (optional)"},
				"stream": map[string]any{"type": "boolean", "description": "Send PCM chunks during synthesis"},
			},
			"required": []string{"text"},
		},
	}
}

type streamChunkKey struct{}

// WithStreamChunkCallback attaches a sink for the duration of a tool call.
func WithStreamChunkCallback(ctx context.Context, cb func([]byte)) context.Context {
	return context.WithValue(ctx, streamChunkKey{}, cb)
}

const maxAudioBytes = 32 << 20

func (t *Tool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Text   string `json:"text"`
		Model  string `json:"model"`
		Voice  string `json:"voice"`
		Stream bool   `json:"stream"`
	}
	if len(raw) > 1<<20 || json.Unmarshal(raw, &args) != nil || strings.TrimSpace(args.Text) == "" {
		return nil, errors.New("speech requires text")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir := t.dir
	if project, ok := sandbox.AuthorizedRootFromContext(ctx); ok {
		dir = project
	}
	if !filepath.IsAbs(dir) || t.render == nil {
		return nil, errors.New("speech workspace or engine unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var pcm bytes.Buffer
	rate := 0
	cb, _ := ctx.Value(streamChunkKey{}).(func([]byte))
	err := t.render(ctx, args.Text, args.Model, args.Voice, func(hz int, chunk []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if hz < 8000 || hz > 192000 || rate != 0 && hz != rate || len(chunk) == 0 || len(chunk)%2 != 0 || len(chunk) > maxAudioBytes-pcm.Len() {
			return errors.New("invalid or oversized speech audio")
		}
		rate = hz
		pcm.Write(chunk)
		if args.Stream && cb != nil {
			cb(bytes.Clone(chunk))
		}
		return nil
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var reason UserError
	if errors.As(err, &reason) {
		return nil, fmt.Errorf("speech generation failed: %w", reason)
	}
	if err != nil {
		return nil, errors.New("speech generation failed, check the engine and voice in Settings")
	}
	if pcm.Len() == 0 {
		return nil, errors.New("speech generation failed: the speech service returned no audio")
	}
	return save(ctx, dir, rate, pcm.Bytes())
}

func save(ctx context.Context, dir string, rate int, pcm []byte) (any, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("cannot open speech workspace")
	}
	defer root.Close()
	if err := root.MkdirAll("tmp", 0700); err != nil {
		return nil, errors.New("cannot open speech output folder")
	}
	name := fmt.Sprintf("tts_%s.wav", uuid.NewString())
	path := filepath.Join("tmp", name)
	f, err := root.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return nil, errors.New("cannot create speech output")
	}
	var header [44]byte
	copy(header[:], "RIFF")
	copy(header[8:], "WAVEfmt ")
	write := binary.LittleEndian.PutUint32
	write(header[4:], uint32(36+len(pcm)))
	write(header[16:], 16)
	header[20], header[22] = 1, 1
	write(header[24:], uint32(rate))
	write(header[28:], uint32(rate*2))
	header[32], header[34] = 2, 16
	copy(header[36:], "data")
	write(header[40:], uint32(len(pcm)))
	if _, err = f.Write(header[:]); err == nil {
		_, err = f.Write(pcm)
	}
	if err = errors.Join(err, f.Close(), ctx.Err()); err != nil {
		_ = root.Remove(path)
		return nil, errors.New("speech output was not saved")
	}
	return map[string]any{"ok": true, "file_path": filepath.ToSlash(path), "filename": name}, nil
}
