package skills

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"manifold/assets"
)

func bundleV1() fstest.MapFS {
	return fstest.MapFS{
		"alpha/SKILL.md":        {Data: []byte("---\nname: alpha\ndescription: A\n---\nv1")},
		"alpha/references/x.md": {Data: []byte("ref v1")},
		"alpha/scripts/run.sh":  {Data: []byte("#!/bin/sh\necho hi")},
		"beta/SKILL.md":         {Data: []byte("---\nname: beta\ndescription: B\n---\nb")},
	}
}

func read(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatalf("read %v: %v", parts, err)
	}
	return string(b)
}

func TestInstallBundledSkillsFreshCopy(t *testing.T) {
	dest := t.TempDir()
	names, err := InstallBundledSkills(bundleV1(), dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "alpha" || names[1] != "beta" {
		t.Fatalf("names=%v", names)
	}
	if got := read(t, dest, "alpha", "SKILL.md"); got != "---\nname: alpha\ndescription: A\n---\nv1" {
		t.Fatalf("alpha SKILL.md=%q", got)
	}
	if got := read(t, dest, "alpha", "references", "x.md"); got != "ref v1" {
		t.Fatalf("ref=%q", got)
	}
	// .sh files are made executable.
	info, err := os.Stat(filepath.Join(dest, "alpha", "scripts", "run.sh"))
	if err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("run.sh should be executable, mode=%v err=%v", info.Mode(), err)
	}
}

func TestInstallBundledSkillsSkipsUnchanged(t *testing.T) {
	dest := t.TempDir()
	if _, err := InstallBundledSkills(bundleV1(), dest); err != nil {
		t.Fatal(err)
	}
	// A user/local marker inside a bundled skill must survive a no-op reinstall
	// (proving unchanged skills are not rewritten).
	sentinel := filepath.Join(dest, "alpha", "SKILL.md")
	if err := os.WriteFile(sentinel, []byte("LOCALLY EDITED"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallBundledSkills(bundleV1(), dest); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dest, "alpha", "SKILL.md"); got != "LOCALLY EDITED" {
		t.Fatalf("unchanged skill must not be rewritten, got %q", got)
	}
}

func TestInstallBundledSkillsOverwritesChanged(t *testing.T) {
	dest := t.TempDir()
	if _, err := InstallBundledSkills(bundleV1(), dest); err != nil {
		t.Fatal(err)
	}
	// The original, untouched install follows the new upstream version.
	v2 := bundleV1()
	v2["alpha/SKILL.md"] = &fstest.MapFile{Data: []byte("v2 content")}
	delete(v2, "alpha/references/x.md") // a file removed from the skill
	if _, err := InstallBundledSkills(v2, dest); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dest, "alpha", "SKILL.md"); got != "v2 content" {
		t.Fatalf("changed skill not overwritten, got %q", got)
	}
	if _, err := os.Stat(filepath.Join(dest, "alpha", "references", "x.md")); !os.IsNotExist(err) {
		t.Fatal("removed-from-bundle file should be gone after reinstall")
	}
}

func TestInstallBundledSkillsRemovesDroppedAndKeepsUserSkills(t *testing.T) {
	dest := t.TempDir()
	if _, err := InstallBundledSkills(bundleV1(), dest); err != nil {
		t.Fatal(err)
	}
	// A user-authored skill that the bundle never managed.
	userDir := filepath.Join(dest, "mine")
	_ = os.MkdirAll(userDir, 0o755)
	_ = os.WriteFile(filepath.Join(userDir, "SKILL.md"), []byte("mine"), 0o644)

	// Next release drops beta.
	v2 := fstest.MapFS{"alpha/SKILL.md": {Data: []byte("a")}}
	names, err := InstallBundledSkills(v2, dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "alpha" {
		t.Fatalf("names=%v", names)
	}
	if _, err := os.Stat(filepath.Join(dest, "beta")); !os.IsNotExist(err) {
		t.Fatal("dropped bundled skill should be removed")
	}
	if got := read(t, dest, "mine", "SKILL.md"); got != "mine" {
		t.Fatalf("user skill must be preserved, got %q", got)
	}
}

func TestInstallBundledSkillsRecopiesMissingDest(t *testing.T) {
	dest := t.TempDir()
	if _, err := InstallBundledSkills(bundleV1(), dest); err != nil {
		t.Fatal(err)
	}
	// User deletes the dir but the manifest still records the hash.
	if err := os.RemoveAll(filepath.Join(dest, "alpha")); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallBundledSkills(bundleV1(), dest); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dest, "alpha", "SKILL.md"); got == "" {
		t.Fatal("missing dest should be re-copied")
	}
}

func TestBundledSkillOwnership(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"before first install", "changed upstream", "dropped", "added file", "missing manifest", "damaged manifest"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if name != "before first install" {
				_, err := InstallBundledSkills(bundleV1(), dir)
				require.NoError(t, err)
			} else {
				require.NoError(t, os.Mkdir(filepath.Join(dir, "alpha"), 0700))
			}
			local := filepath.Join(dir, "alpha", "SKILL.md")
			if name == "added file" {
				local = filepath.Join(dir, "alpha", "notes")
			}
			require.NoError(t, os.WriteFile(local, []byte("my work"), 0600))
			manifest := filepath.Join(dir, bundledManifestName)
			switch name {
			case "missing manifest":
				require.NoError(t, os.Remove(manifest))
			case "damaged manifest":
				require.NoError(t, os.WriteFile(manifest, []byte("{"), 0600))
			}
			next := fstest.MapFS{"alpha/SKILL.md": {Data: []byte("upgrade")}}
			if name == "dropped" || name == "added file" {
				next = fstest.MapFS{}
			}
			for range 2 {
				installed, err := InstallBundledSkills(next, dir)
				require.NoError(t, err)
				require.Equal(t, "my work", read(t, local))
				require.NotContains(t, installed, "alpha")
				require.NotContains(t, loadBundledManifest(dir), "alpha")
			}
		})
	}
}

func TestSkillManifestConfinement(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dest := filepath.Join(parent, "skills")
	require.NoError(t, os.Mkdir(dest, 0700))
	outside := filepath.Join(parent, "personal")
	require.NoError(t, os.Mkdir(outside, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "file"), []byte("keep"), 0600))
	require.NoError(t, saveBundledManifest(dest, map[string]string{"../personal": "ignored", ".": "invalid"}))
	_, err := InstallBundledSkills(fstest.MapFS{}, dest)
	require.NoError(t, err)
	require.Equal(t, "keep", read(t, outside, "file"))
	if err := os.Symlink(outside, filepath.Join(dest, "alpha")); err != nil {
		t.Skip("symlinks unavailable")
	}
	names, err := InstallBundledSkills(bundleV1(), dest)
	require.NoError(t, err)
	require.Equal(t, []string{"beta"}, names)
	require.Equal(t, "keep", read(t, outside, "file"))
	require.NoFileExists(t, filepath.Join(outside, "SKILL.md"))
}

// Earlier versions bundled manifold-api, a shell client for the private port.
// Upgrading removes an unmodified copy and leaves an edited one to the user.
func TestRetireOnlyOriginalControlSkill(t *testing.T) {
	t.Parallel()
	current, err := fs.Sub(assets.Skills, "skills")
	require.NoError(t, err)
	earlier := fstest.MapFS{
		"manifold-api/SKILL.md":             {Data: []byte("discover the desktop port")},
		"warpp-workflow-authoring/SKILL.md": {Data: []byte("older workflow guide")},
	}
	for _, edit := range []bool{false, true} {
		dir := t.TempDir()
		_, err := InstallBundledSkills(earlier, dir)
		require.NoError(t, err)
		file := filepath.Join(dir, "manifold-api", "SKILL.md")
		require.FileExists(t, file)
		if edit {
			require.NoError(t, os.WriteFile(file, []byte("my instructions"), 0600))
		}
		for range 2 {
			names, err := InstallBundledSkills(current, dir)
			require.NoError(t, err)
			require.Contains(t, names, "warpp-workflow-authoring")
			require.NotContains(t, names, "manifold-api")
			if edit {
				require.Equal(t, "my instructions", read(t, file))
			} else {
				require.NoDirExists(t, filepath.Dir(file))
			}
		}
	}
}
