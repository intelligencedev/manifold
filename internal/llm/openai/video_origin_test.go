package openai

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"manifold/internal/config"
	"manifold/internal/llm"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/stretchr/testify/require"
)

func TestVideoDoesNotFollowProviderSuppliedForeignURLs(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected cross-origin request") }))
	defer s.Close()
	client := New(config.OpenAIConfig{BaseURL: "http://127.0.0.1:1/v1", APIKey: "fixture"}, s.Client())
	if _, err := client.downloadGeneratedVideo(t.Context(), s.URL+"/result", ""); err == nil {
		t.Error("download allowed")
	}
	if _, err := client.doVideoJSON(t.Context(), http.MethodGet, s.URL+"/status", nil); err == nil {
		t.Error("poll allowed")
	}
}

func TestVideoRedirectStaysOnProvider(t *testing.T) {
	t.Parallel()
	var foreign atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		foreign.Add(1)
		fmt.Fprint(w, "{}")
	}))
	defer other.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok" {
			fmt.Fprint(w, "{}")
			return
		}
		if r.URL.Path == "/local" {
			http.Redirect(w, r, "/ok", http.StatusTemporaryRedirect)
			return
		}
		http.Redirect(w, r, other.URL+"/private?signature=private-value", http.StatusTemporaryRedirect)
	}))
	defer provider.Close()
	base := provider.Client()
	client := New(config.OpenAIConfig{BaseURL: provider.URL, APIKey: "fixture"}, base)
	_, err := client.doVideoJSON(t.Context(), http.MethodGet, provider.URL+"/local", nil)
	require.ErrorContains(t, err, "307")
	_, err = client.doVideoJSON(t.Context(), http.MethodGet, provider.URL+"/poll?key=private-value", nil)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private-value")
	_, err = client.downloadGeneratedVideo(t.Context(), provider.URL+"/video", "")
	require.Error(t, err)
	require.Zero(t, foreign.Load())
	require.Nil(t, base.CheckRedirect)
}

func TestVideoRejectsOversizeAndPrivateFailures(t *testing.T) {
	t.Parallel()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/videos":
			fmt.Fprint(w, `{"polling_url":"http://`+r.Host+`/poll"}`)
		case "/poll":
			fmt.Fprint(w, `{"status":"failed","error":"private-value"}`)
		case "/large":
			w.Header().Set("Content-Length", "67108865")
			w.WriteHeader(200)
		case "/empty":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "private-value", http.StatusForbidden)
		}
	}))
	defer provider.Close()
	client := New(config.OpenAIConfig{BaseURL: provider.URL, APIKey: "fixture"}, provider.Client())
	_, err := client.submitAndPollVideo(t.Context(), "model", "fixture")
	require.ErrorContains(t, err, "failed")
	require.NotContains(t, err.Error(), "private-value")
	for _, path := range []string{"/large", "/empty", "/error"} {
		result, err := client.downloadGeneratedVideo(t.Context(), provider.URL+path, "")
		require.Error(t, err, path)
		require.Empty(t, result.Data)
		require.NotContains(t, err.Error(), "private-value")
	}
	_, err = client.doVideoJSON(t.Context(), http.MethodGet, provider.URL+"/error", nil)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private-value")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = client.downloadGeneratedVideo(ctx, provider.URL+"/error", "")
	require.ErrorIs(t, err, context.Canceled)
}

func TestVideoLogsOmitResultAddress(t *testing.T) {
	previous := log.Logger
	defer func() { log.Logger = previous }()
	var dst bytes.Buffer
	log.Logger = zerolog.New(&dst)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/videos" {
			fmt.Fprintf(w, `{"video_url":"http://%s/content?signature=private-value"}`, r.Host)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		fmt.Fprint(w, "fixture")
	}))
	defer server.Close()
	c := New(config.OpenAIConfig{BaseURL: server.URL, APIKey: "fixture"}, server.Client())
	_, err := c.chatWithVideoGeneration(t.Context(), []llm.Message{{Role: "user", Content: "fixture"}}, "test")
	require.NoError(t, err)
	require.Contains(t, dst.String(), "video_generation_ok")
	require.NotContains(t, dst.String(), "private-value")
}

func TestVideoResponseEnforcesStreamedSize(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"a", "abcd", "abcde"} {
		resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}
		got, err := readVideoResponse(t.Context(), resp, 4)
		resp.Body.Close()
		if len(body) > 4 {
			require.Error(t, err)
			require.Empty(t, got)
		} else {
			require.NoError(t, err)
			require.Equal(t, body, string(got))
		}
	}
}
