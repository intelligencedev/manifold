package mcpbridge

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"manifold/internal/control"
	"manifold/internal/externalaccess"
	"manifold/internal/externalapi"
)

type stubStatus struct{}

func (stubStatus) Status(context.Context) (control.Status, error) {
	return control.Status{Status: "ok", Version: "0.1.0", Ready: true, ActiveDBGeneration: "manifold.db"}, nil
}

func TestParseArgsAndEnvRejectsCLITokenAndRemoteHost(t *testing.T) {
	t.Parallel()
	_, err := parseArgsAndEnv([]string{"--token", "secret"}, func(string) string { return "" })
	require.Error(t, err)
	require.Contains(t, err.Error(), "command line")

	_, err = parseArgsAndEnv(nil, func(k string) string {
		if k == EnvEndpoint {
			return "http://example.com:41900/mcp"
		}
		return "tok"
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "loopback")

	_, err = parseArgsAndEnv(nil, func(string) string { return "" })
	require.Error(t, err)
	require.Contains(t, err.Error(), EnvToken)
}

func TestStdioBridgeEndToEndAgainstStreamableHTTP(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	store, err := externalaccess.OpenStore(ctx, filepath.Join(t.TempDir(), externalaccess.StoreFilename))
	require.NoError(t, err)
	defer store.Close()

	_, err = store.UpdateConfig(ctx, true, false, 41900, "manifold.db")
	require.NoError(t, err)

	created, err := store.CreateToken(ctx, externalaccess.CreateTokenInput{
		Label:  "Stdio Client",
		Preset: externalaccess.PresetObserver,
	})
	require.NoError(t, err)

	svc := control.NewService(control.Dependencies{Status: stubStatus{}})
	gw := externalapi.NewGateway(svc, store)
	ts := httptest.NewServer(gw.Handler())
	defer ts.Close()

	// Pipe stdio client <-> bridge Serve
	clientToBridgeR, clientToBridgeW := io.Pipe()
	bridgeToClientR, bridgeToClientW := io.Pipe()

	bridgeDone := make(chan error, 1)
	go func() {
		bridgeDone <- Serve(ctx, Config{
			Endpoint: ts.URL + "/mcp",
			Token:    created.Token,
			Timeout:  5 * time.Second,
		}, clientToBridgeR, bridgeToClientW)
		_ = bridgeToClientW.Close()
	}()

	harnessClient := mcp.NewClient(&mcp.Implementation{Name: "harness", Version: "1.0.0"}, nil)
	session, err := harnessClient.Connect(ctx, &mcp.IOTransport{
		Reader: bridgeToClientR,
		Writer: clientToBridgeW,
	}, nil)
	require.NoError(t, err)

	toolsRes, err := session.ListTools(ctx, nil)
	require.NoError(t, err)
	var names []string
	for _, tool := range toolsRes.Tools {
		names = append(names, tool.Name)
	}
	require.Contains(t, names, "manifold_status")

	callRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "manifold_status"})
	require.NoError(t, err)
	require.False(t, callRes.IsError)

	resRead, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "manifold://capabilities"})
	require.NoError(t, err)
	require.Len(t, resRead.Contents, 1)
	require.Contains(t, resRead.Contents[0].Text, created.Principal.ID)

	// Closing stdio exits bridge cleanly.
	require.NoError(t, session.Close())
	_ = clientToBridgeW.Close()
	require.NoError(t, <-bridgeDone)
}

func TestRunCommandReturnsFalseForNonMCPArgs(t *testing.T) {
	t.Parallel()
	var stderr bytes.Buffer
	handled, code := RunCommand([]string{"--version"}, io.NopCloser(bytes.NewReader(nil)), nil, &stderr)
	require.False(t, handled)
	require.Equal(t, 0, code)
}
