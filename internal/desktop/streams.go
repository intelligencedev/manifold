package desktop

import (
	"fmt"
	"net"
	"net/url"
	"runtime"
)

// StreamConfig is delivered only through the native binding, never an HTTP
// endpoint or persistent frontend storage.
type StreamConfig struct {
	BaseURL string `json:"baseURL"`
	Token   string `json:"token"`
}

// Streams provides direct access to the private backend where Wails buffers SSE.
type Streams struct {
	config *StreamConfig
}

// NewStreams configures streaming for a token-protected, loopback backend.
// External backends retain their existing proxy and authentication behavior.
func NewStreams(backendURL, token string) (*Streams, error) {
	s := &Streams{}
	if token == "" {
		return s, nil
	}
	target, err := url.Parse(backendURL)
	if err != nil {
		return nil, fmt.Errorf("desktop: invalid stream backend URL")
	}
	ip := net.ParseIP(target.Hostname())
	if target.Scheme != "http" || ip == nil || !ip.IsLoopback() || target.User != nil || target.RawQuery != "" || target.Fragment != "" || (target.Path != "" && target.Path != "/") {
		return nil, fmt.Errorf("desktop: stream backend must be an HTTP loopback origin")
	}
	s.config = &StreamConfig{BaseURL: target.Scheme + "://" + target.Host, Token: token}
	return s, nil
}

// GetConfig bypasses the buffering WebView2 asset bridge on Windows. It returns
// the backend token, so the UI may call it only through RequireOrigin.
func (s *Streams) GetConfig() *StreamConfig {
	if runtime.GOOS != "windows" {
		return nil
	}
	return s.config
}
