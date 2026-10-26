package filetool

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/sandbox"
)

// offCtx builds the same context a host constructs for an off-mode run: a valid
// base directory plus the resolved launch mode. Production resolves the mode
// once at launch and installs it process-wide; tests attach it on the context,
// which the shared resolver folds the same way.
func offCtx(base string) context.Context {
	ctx := sandbox.WithBaseDir(context.Background(), base)
	return sandbox.WithSandboxMode(ctx, config.SandboxModeOff)
}

func confinedCtx(base string) context.Context {
	return sandbox.WithBaseDir(context.Background(), base)
}

func TestOffModeReadsAndWritesOutsidePaths(t *testing.T) {
	t.Parallel()

	project := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("outside"), 0o644))

	read := NewReadTool([]string{project}, 0)
	respAny, err := read.Call(offCtx(project), json.RawMessage(`{"path":"`+jsonEscape(outsideFile)+`"}`))
	require.NoError(t, err)
	resp := respAny.(readResult)
	require.True(t, resp.OK, "off mode must read an absolute outside file: %+v", resp)
	require.Equal(t, "outside", resp.Content)

	write := NewWriteTool([]string{project}, 0)
	writeAny, err := write.Call(offCtx(project), json.RawMessage(`{"path":"`+jsonEscape(filepath.Join(outsideDir, "new.txt"))+`","content":"ok"}`))
	require.NoError(t, err)
	require.True(t, writeAny.(writeResult).OK)

	// Escape via .. also works in off mode.
	rel, err := filepath.Rel(project, outsideFile)
	require.NoError(t, err)
	respAny, err = read.Call(offCtx(project), json.RawMessage(`{"path":"`+jsonEscape(rel)+`"}`))
	require.NoError(t, err)
	require.True(t, respAny.(readResult).OK)
}

func TestConfinedModesRejectOutsidePaths(t *testing.T) {
	t.Parallel()

	project := t.TempDir()
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("outside"), 0o644))

	read := NewReadTool([]string{project}, 0)
	respAny, err := read.Call(confinedCtx(project), json.RawMessage(`{"path":"`+jsonEscape(outsideFile)+`"}`))
	require.NoError(t, err)
	require.False(t, respAny.(readResult).OK, "confined mode must reject an absolute outside file")
}

func TestOffModeEditAndDeleteOutsidePaths(t *testing.T) {
	t.Parallel()

	project := t.TempDir()
	outsideDir := t.TempDir()
	target := filepath.Join(outsideDir, "target.txt")
	require.NoError(t, os.WriteFile(target, []byte("one two\n"), 0o644))

	edit := NewEditTool([]string{project}, 0)
	respAny, err := edit.Call(offCtx(project), json.RawMessage(`{"path":"`+jsonEscape(target)+`","old_content":"one two","new_content":"one three"}`))
	require.NoError(t, err)
	require.True(t, respAny.(editResult).OK, "off mode must edit an outside file: %+v", respAny)

	data, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "one three\n", string(data))

	del := NewDeleteTool([]string{project})
	respAny, err = del.Call(offCtx(project), json.RawMessage(`{"path":"`+jsonEscape(target)+`"}`))
	require.NoError(t, err)
	require.True(t, respAny.(deleteResult).OK)
	_, err = os.Stat(target)
	require.True(t, os.IsNotExist(err))
}

func TestOffModeStillRequiresValidBase(t *testing.T) {
	t.Parallel()

	read := NewReadTool([]string{t.TempDir()}, 0)
	// No base directory established at all: still an error in off mode. The
	// mode removes path containment after a valid base exists, not the need to
	// establish one.
	respAny, err := read.Call(context.Background(), json.RawMessage(`{"path":"whatever.txt"}`))
	require.NoError(t, err)
	require.False(t, respAny.(readResult).OK)
}

func jsonEscape(s string) string {
	out, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(out[1 : len(out)-1])
}

func TestOffModeFilePatchAndSHAProtection(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	target := filepath.Join(t.TempDir(), "target.txt")
	require.NoError(t, os.WriteFile(target, []byte("one\ntwo\n"), 0600))
	tool := NewPatchTool([]string{base}, 0)
	raw, err := json.Marshal(patchArgs{Path: target, StartLine: 1, EndLine: 1, Content: "ONE", ExpectedSHA256: sha256Hex([]byte("wrong"))})
	require.NoError(t, err)
	result, err := tool.Call(offCtx(base), raw)
	require.NoError(t, err)
	require.False(t, result.(patchResult).OK)
	raw, err = json.Marshal(patchArgs{Path: target, StartLine: 1, EndLine: 1, Content: "ONE", ExpectedSHA256: sha256Hex([]byte("one\ntwo\n"))})
	require.NoError(t, err)
	result, err = tool.Call(offCtx(base), raw)
	require.NoError(t, err)
	require.True(t, result.(patchResult).OK, "%+v", result)
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "ONE\ntwo\n", string(data))
}

func TestOffModeRetainsMountedProjectAuthorization(t *testing.T) {
	t.Parallel()
	allowed, mount := t.TempDir(), t.TempDir()
	target := filepath.Join(t.TempDir(), "outside")
	require.NoError(t, os.WriteFile(target, []byte("ok"), 0600))
	tool := NewReadTool([]string{allowed}, 0)
	raw, _ := json.Marshal(map[string]string{"path": target})
	result, err := tool.Call(offCtx(mount), raw)
	require.NoError(t, err)
	require.False(t, result.(readResult).OK)
	ctx := sandbox.WithSandboxMode(sandbox.WithAuthorizedRoot(context.Background(), mount), config.SandboxModeOff)
	result, err = tool.Call(ctx, raw)
	require.NoError(t, err)
	require.True(t, result.(readResult).OK)
}
