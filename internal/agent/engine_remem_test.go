package agent

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"manifold/internal/llm"

	"github.com/stretchr/testify/require"
)

func TestAddMemoryNotes(t *testing.T) {
	t.Parallel()
	msgs := func() []llm.Message { return []llm.Message{{Role: "user", Content: "deploy"}} }
	require.Equal(t, "deploy", addMemoryNotes(context.Background(), msgs())[0].Content)

	ctx := context.WithValue(context.Background(), memoryNotesKey{}, "check the ingress class")
	got := addMemoryNotes(ctx, msgs())[0].Content
	require.Contains(t, got, "check the ingress class")
	require.Contains(t, got, "unverified advice")
	require.Contains(t, got, "deploy")

	ctx = context.WithValue(context.Background(), memoryNotesKey{}, strings.Repeat("é", 4000))
	got = addMemoryNotes(ctx, msgs())[0].Content
	require.True(t, utf8.ValidString(got))
	require.Less(t, len(got), maxMemoryNotesBytes+600)
}
