package mcpclient

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/tools"
)

func TestRegisterFromConfigRecordsFailures(t *testing.T) {
	m := NewManager()
	reg := tools.NewRegistry()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cfg := config.MCPConfig{Servers: []config.MCPServerConfig{
		{Name: "broken", Command: "manifold-nonexistent-binary"},
	}}
	err := m.RegisterFromConfig(ctx, reg, cfg)
	require.NoError(t, err) // registration is non-fatal

	failures := m.Failures()
	require.Contains(t, failures, "broken")
	require.NotEmpty(t, failures["broken"])
}
