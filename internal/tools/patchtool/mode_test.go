package patchtool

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

func mustJSON(s string) string {
	out, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(out)
}

func patchArgs(patch string) json.RawMessage {
	return json.RawMessage(`{"patch":` + mustJSON(patch) + `}`)
}

func offCtx(base string) context.Context {
	return sandbox.WithSandboxMode(sandbox.WithBaseDir(context.Background(), base), config.SandboxModeOff)
}

func TestPatchToolOffModeAppliesOutsideBase(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	outsideDir := t.TempDir()
	target := filepath.Join(outsideDir, "outside.txt")
	require.NoError(t, os.WriteFile(target, []byte("one\ntwo\n"), 0o644))

	tool := New(base)
	patch := "*** Begin Patch\n*** Update File: " + target + "\n@@\n-one\n+ONE\n*** End Patch"
	resAny, err := tool.Call(offCtx(base), patchArgs(patch))
	require.NoError(t, err)
	res := resAny.(callResult)
	require.True(t, res.OK, "off mode must patch an outside file: %+v", res)

	data, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "ONE\ntwo\n", string(data))
}

func TestPatchToolConfinedRejectsOutsideBase(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside.txt")
	require.NoError(t, os.WriteFile(target, []byte("one\n"), 0o644))

	tool := New(base)
	patch := "*** Begin Patch\n*** Update File: " + target + "\n@@\n-one\n+ONE\n*** End Patch"
	resAny, err := tool.Call(sandbox.WithBaseDir(context.Background(), base), patchArgs(patch))
	require.NoError(t, err)
	require.False(t, resAny.(callResult).OK, "confined mode must reject an outside patch path: %+v", resAny)
}

func TestPatchToolOffModeStillRequiresBase(t *testing.T) {
	t.Parallel()

	tool := New("")
	patch := "*** Begin Patch\n*** Add File: new.txt\n+x\n*** End Patch"
	resAny, err := tool.Call(sandbox.WithSandboxMode(context.Background(), config.SandboxModeOff), patchArgs(patch))
	require.NoError(t, err)
	res, ok := resAny.(callResult)
	require.True(t, ok)
	require.False(t, res.OK, "no base directory established must remain an error in off mode: %+v", res)
}

func TestOffModePatchMoveAddDeleteAndDryRun(t *testing.T) {
	t.Parallel()
	base, outside := t.TempDir(), t.TempDir()
	source := filepath.Join(base, "source.txt")
	dest := filepath.Join(outside, "moved.txt")
	added := filepath.Join(outside, "added.txt")
	require.NoError(t, os.WriteFile(source, []byte("old\n"), 0600))
	tool := New(base)
	patch := "*** Begin Patch\n*** Update File: source.txt\n*** Move to: " + dest + "\n@@\n-old\n+new\n*** Add File: " + added + "\n+added\n*** End Patch"
	raw, err := json.Marshal(callArgs{Patch: patch, DryRun: true})
	require.NoError(t, err)
	result, err := tool.Call(offCtx(base), raw)
	require.NoError(t, err)
	require.True(t, result.(callResult).OK, "%+v", result)
	_, err = os.Stat(dest)
	require.True(t, os.IsNotExist(err))
	result, err = tool.Call(offCtx(base), patchArgs(patch))
	require.NoError(t, err)
	require.True(t, result.(callResult).OK, "%+v", result)
	data, err := os.ReadFile(dest)
	require.NoError(t, err)
	require.Equal(t, "new\n", string(data))
	info, err := os.Stat(dest)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	_, err = os.Stat(source)
	require.True(t, os.IsNotExist(err))
	result, err = tool.Call(offCtx(base), patchArgs("*** Begin Patch\n*** Delete File: "+added+"\n*** End Patch"))
	require.NoError(t, err)
	require.True(t, result.(callResult).OK)
	_, err = os.Stat(added)
	require.True(t, os.IsNotExist(err))
}
