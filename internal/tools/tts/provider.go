package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"manifold/internal/config"
)

// New is retained for the legacy command until the product cut. The desktop
// uses NewRenderer with its live configuration and in-process engines.
func New(cfg config.Config, client *http.Client) *Tool {
	return NewRenderer(cfg.Workdir, func(ctx context.Context, text, model, voice string, write func(int, []byte) error) error {
		base := strings.TrimRight(cfg.TTS.BaseURL, "/")
		var key string
		if base == "" {
			base = strings.TrimRight(cfg.LLMClient.OpenAI.BaseURL, "/")
			key = cfg.LLMClient.OpenAI.APIKey
		}
		u, err := url.Parse(base)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || cfg.TTS.APIKeySecret != "" || cfg.TTS.Engine == "born" ||
			u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())) {
			return errors.New("configure speech in the desktop app")
		}
		if model == "" {
			model = cfg.TTS.Model
		}
		if model == "" {
			model = "gpt-4o-mini-tts"
		}
		if voice == "" {
			voice = cfg.TTS.Voice
		}
		payload := map[string]any{"input": text, "model": model, "voice": voice, "response_format": "pcm"}
		body, rate, err := OpenPCM(ctx, client, strings.TrimSuffix(base, "/v1")+"/v1", key, payload, 24000)
		if err != nil {
			return err
		}
		defer body.Close()
		return ReadPCM(ctx, body, rate, write)
	})
}

// OpenPCM opens the selected speech provider and validates the advertised rate.
// The caller owns the returned body. Never follow redirects with speech data.
// ErrUnreachable reports that no response came back from the speech service:
// it is not running, not reachable, or the connection was refused.
var ErrUnreachable = errors.New("speech service unreachable")

// UserError is a speech failure written for the user. The speech tool passes
// its text to the agent; any other render error is reported generically so
// provider text never reaches the chat.
type UserError string

func (e UserError) Error() string { return string(e) }

func OpenPCM(ctx context.Context, client *http.Client, base, key string, payload map[string]any, rate int) (io.ReadCloser, int, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, errors.New("invalid speech options")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/audio/speech", bytes.NewReader(data))
	if err != nil {
		return nil, 0, errors.New("invalid speech endpoint")
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if client == nil {
		client = http.DefaultClient
	}
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, ErrUnreachable
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, 0, errors.New("speech provider rejected the request")
	}
	if raw := res.Header.Get("X-Sample-Rate"); raw != "" {
		rate, err = strconv.Atoi(raw)
	}
	if err != nil || rate < 8000 || rate > 192000 {
		res.Body.Close()
		return nil, 0, errors.New("invalid speech sample rate")
	}
	return res.Body, rate, nil
}

// ReadPCM carries split samples across reads. A short final sample or empty
// response fails the entire call even after earlier chunks reached playback.
func ReadPCM(ctx context.Context, body io.Reader, rate int, write func(int, []byte) error) error {
	buf := make([]byte, 16<<10)
	carry, total := 0, 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := body.Read(buf[carry:])
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n += carry
		size := n &^ 1
		if size > 0 {
			total += size
			if total > maxAudioBytes {
				return errors.New("speech exceeds audio limit")
			}
			if e := write(rate, buf[:size]); e != nil {
				return e
			}
		}
		carry = n - size
		if carry > 0 {
			buf[0] = buf[size]
		}
		if err != nil {
			if err == io.EOF && carry == 0 && total > 0 {
				return ctx.Err()
			}
			return errors.New("speech stream incomplete")
		}
	}
}
