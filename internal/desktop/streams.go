package desktop

import (
	"runtime"

	"manifold/internal/desktopauth"
)

// StreamConfig is delivered only through the native binding, never an HTTP
// endpoint or persistent frontend storage.
type StreamConfig struct {
	BaseURL string `json:"baseURL"`
	Token   string `json:"token"`
}

// Streams provides direct access to the private backend where Wails buffers SSE.
type Streams struct {
	stopped <-chan struct{}
	config  *StreamConfig
}

// NewStreams configures streaming for a token-protected, loopback backend.
// External backends retain their existing proxy and authentication behavior.
func NewStreams(stopped <-chan struct{}, backendURL, token string) (*Streams, error) {
	s := &Streams{stopped: stopped}
	if token == "" {
		return s, nil
	}
	target, err := desktopauth.BackendURL(backendURL, true)
	if err != nil {
		return nil, err
	}
	s.config = &StreamConfig{BaseURL: target.Scheme + "://" + target.Host, Token: token}
	return s, nil
}

// GetConfig bypasses the buffering WebView2 asset bridge on Windows. It returns
// the backend token, so the UI may call it only through RequireOrigin.
func (s *Streams) GetConfig() *StreamConfig {
	select {
	case <-s.stopped:
		return nil
	default:
	}
	if runtime.GOOS != "windows" {
		return nil
	}
	return s.config
}
