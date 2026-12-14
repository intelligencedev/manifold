package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"manifold/internal/config"
)

type embedReq struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embedResp struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

// EmbedText calls the configured embedding endpoint and returns one embedding
// per input string. Caller should provide cfg loaded from config.Load().
func EmbedText(ctx context.Context, cfg config.EmbeddingConfig, inputs []string) ([][]float32, error) {
	if len(inputs) == 0 {
		return nil, fmt.Errorf("no inputs")
	}
	reqBody, _ := json.Marshal(embedReq{Model: cfg.Model, Input: inputs})
	timeout := time.Duration(cfg.Timeout) * time.Second
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	url := strings.TrimRight(cfg.BaseURL, "/") + "/" + strings.TrimLeft(cfg.Path, "/")
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, errors.New("invalid embedding endpoint")
	}
	for k, v := range cfg.Headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	if cfg.APIKey != "" && cfg.APIHeader != "" && req.Header.Get(cfg.APIHeader) == "" && req.Header.Get("Authorization") == "" {
		value := cfg.APIKey
		if strings.EqualFold(cfg.APIHeader, "Authorization") {
			value = "Bearer " + value
		}
		req.Header.Set(cfg.APIHeader, value)
	}
	req.Header.Set("Content-Type", "application/json")
	// Inputs may include private memory. Never replay a request or custom
	// credential at an endpoint selected by the remote service.
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		if cctx.Err() != nil {
			return nil, cctx.Err()
		}
		return nil, errors.New("embedding connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("embedding service returned HTTP %d", resp.StatusCode)
	}
	const maxResponse = 16 << 20
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(bodyBytes) > maxResponse {
		return nil, errors.New("cannot read bounded embedding response")
	}
	var er embedResp
	if json.Unmarshal(bodyBytes, &er) != nil {
		return nil, errors.New("invalid embedding response")
	}
	if len(er.Data) != len(inputs) {
		// still return what we have, but consider it an error
		return nil, fmt.Errorf("unexpected embedding count: got %d, want %d", len(er.Data), len(inputs))
	}
	out := make([][]float32, len(er.Data))
	for i := range er.Data {
		if len(er.Data[i].Embedding) == 0 || len(er.Data[i].Embedding) != len(er.Data[0].Embedding) {
			return nil, errors.New("invalid embedding dimensions")
		}
		out[i] = er.Data[i].Embedding
	}
	return out, nil
}

// CheckReachability verifies that the embedding endpoint is reachable and
// responding correctly by sending a small test request.
func CheckReachability(ctx context.Context, cfg config.EmbeddingConfig) error {
	_, err := EmbedText(ctx, cfg, []string{"ping"})
	if err != nil {
		return fmt.Errorf("embedding endpoint reachability check failed: %w", err)
	}
	return nil
}
