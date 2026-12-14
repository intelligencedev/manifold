package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// bundledManifestName tracks which skills were installed from the embedded
// bundle and the content hash they were installed at, so updates only rewrite
// changed skills and user-authored skills are never touched.
const bundledManifestName = ".manifold-bundled.json"

// InstallBundledSkills installs embedded skills under destRoot and returns
// the names it still manages. A collision or a local edit transfers ownership
// to the user, even when the embedded copy changes or disappears.
func InstallBundledSkills(bundled fs.FS, destRoot string) ([]string, error) {
	entries, err := fs.ReadDir(bundled, ".")
	if err != nil {
		return nil, fmt.Errorf("read bundled skills: %w", err)
	}
	if err := os.MkdirAll(destRoot, 0755); err != nil {
		return nil, err
	}
	info, err := os.Lstat(destRoot)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("expected a local skills directory")
	}
	prev := loadBundledManifest(destRoot)
	next := make(map[string]string)
	var installed []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !validSkillDir(name) {
			continue
		}
		hash, err := hashBundledSkill(bundled, name)
		if err != nil {
			return nil, fmt.Errorf("hash bundled skill %s: %w", name, err)
		}
		managed, err := syncSkill(bundled, destRoot, name, prev[name], hash)
		if err != nil {
			return nil, fmt.Errorf("install bundled skill %s: %w", name, err)
		}
		delete(prev, name)
		if managed {
			next[name] = hash
			installed = append(installed, name)
		}
	}
	for name, hash := range prev {
		if !validSkillDir(name) {
			continue
		}
		if _, err := syncSkill(nil, destRoot, name, hash, ""); err != nil {
			return nil, fmt.Errorf("retire bundled skill %s: %w", name, err)
		}
	}
	if err := saveBundledManifest(destRoot, next); err != nil {
		return installed, fmt.Errorf("write bundled manifest: %w", err)
	}
	return installed, nil
}

// A manifest is profile data, never authority to operate on an arbitrary path.
func validSkillDir(name string) bool {
	return filepath.IsLocal(name) && !strings.ContainsAny(name, "/\\:") && !strings.HasPrefix(name, ".")
}

func matchesSkill(root, name, expected string) bool {
	if len(expected) != sha256.Size*2 {
		return false
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return false
	}
	defer dir.Close()
	digest, err := hashBundledSkill(dir.FS(), name)
	return err == nil && digest == expected
}

// syncSkill stages the replacement before moving the old copy. Recheck
// provenance after the move to catch edits made during staging.
func syncSkill(src fs.FS, root, name, previous, want string) (bool, error) {
	dest := filepath.Join(root, name)
	info, err := os.Lstat(dest)
	exists := err == nil
	if exists {
		if !info.IsDir() || !matchesSkill(root, name, previous) {
			return false, nil
		}
		if previous == want {
			return true, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	} else if src == nil {
		return false, nil
	}
	stage, err := os.MkdirTemp(root, ".update-")
	if err != nil {
		return false, err
	}
	old := filepath.Join(stage, name)
	staged := filepath.Join(stage, ".new")
	preserve := false
	defer func() {
		if !preserve {
			_ = os.RemoveAll(stage)
		}
	}()
	if src != nil {
		if err := copyBundledSkill(src, name, staged); err != nil {
			return false, err
		}
	}
	restore := func() error {
		if !exists {
			return nil
		}
		err := os.Rename(old, dest)
		preserve = err != nil
		return err
	}
	if exists {
		if err := os.Rename(dest, old); err != nil {
			return false, err
		}
		if !matchesSkill(stage, name, previous) {
			return false, restore()
		}
	}
	if src == nil {
		return false, nil
	}
	if err := os.Rename(staged, dest); err != nil {
		return false, errors.Join(err, restore())
	}
	return true, nil
}

// hashBundledSkill returns a stable content hash over all files in the bundled
// skill's subtree (paths + bytes), so any change to any file triggers a
// reinstall.
func hashBundledSkill(bundled fs.FS, name string) (string, error) {
	// Preserve the original byte order for manifests written by older builds.
	var paths []string
	err := fs.WalkDir(bundled, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			entries, err := fs.ReadDir(bundled, p)
			if err != nil {
				return err
			}
			// Old manifests have no record of empty directories.
			if len(entries) == 0 {
				return errors.New("untracked empty directory")
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("expected regular files in bundled skill")
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		f, err := bundled.Open(p)
		if err != nil {
			return "", err
		}
		h.Write([]byte(p))
		h.Write([]byte{0})
		_, err = io.Copy(h, f)
		if err := errors.Join(err, f.Close()); err != nil {
			return "", err
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyBundledSkill writes the bundled skill subtree to destDir.
func copyBundledSkill(bundled fs.FS, name, destDir string) error {
	return fs.WalkDir(bundled, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, name), "/")
		target := destDir
		if rel != "" {
			target = filepath.Join(destDir, filepath.FromSlash(rel))
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(bundled, p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if path.Ext(p) == ".sh" {
			mode = 0o755
		}
		return os.WriteFile(target, data, mode)
	})
}

func loadBundledManifest(destRoot string) map[string]string {
	path := filepath.Join(destRoot, bundledManifestName)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return map[string]string{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil || m == nil {
		return map[string]string{}
	}
	return m
}

func saveBundledManifest(destRoot string, m map[string]string) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(destRoot, ".manifest-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(destRoot, bundledManifestName))
}
