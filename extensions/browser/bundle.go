// Package chromebundle contains only the files Chrome loads. Embedding also
// supports single-file Windows installs and unbundled development builds.
package chromebundle

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
)

//go:embed connected/manifest.json connected/driver.js connected/page.js connected/popup.html connected/popup.js connected/protocol.js connected/worker.js
var bundle embed.FS

func Version() string {
	var m struct {
		Version string `json:"version"`
	}
	b, err := bundle.ReadFile("connected/manifest.json")
	if err != nil || json.Unmarshal(b, &m) != nil || !regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}$`).MatchString(m.Version) {
		return ""
	}
	return m.Version
}

// Only one preparation may publish a given version at a time. The desktop
// profile lock excludes other application processes.
var preparation sync.Mutex

// Install publishes a complete, versioned folder. Never overwrite a user's
// modified extension or load extra files from a prior install.
func Install(root string) (string, error) {
	preparation.Lock()
	defer preparation.Unlock()
	return install(root, os.WriteFile)
}

func install(root string, write func(string, []byte, fs.FileMode) error) (string, error) {
	v := Version()
	if v == "" || !filepath.IsAbs(root) {
		return "", errors.New("invalid extension version or location")
	}
	files, err := bundle.ReadDir("connected")
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	dest := filepath.Join(root, "Manifold-for-Chrome-"+v)
	if info, e := os.Lstat(dest); e == nil {
		if !info.IsDir() {
			return "", fs.ErrExist
		}
		entries, e := os.ReadDir(dest)
		// Finder can write its own view metadata when a user opens the folder.
		entries = slices.DeleteFunc(entries, func(f os.DirEntry) bool { return f.Name() == ".DS_Store" && f.Type().IsRegular() })
		if e != nil || len(entries) != len(files) {
			return "", fs.ErrExist
		}
		for i, entry := range entries {
			if entry.Name() != files[i].Name() || !entry.Type().IsRegular() {
				return "", fs.ErrExist
			}
			expected, e := bundle.ReadFile("connected/" + entry.Name())
			if e != nil {
				return "", e
			}
			info, e := entry.Info()
			if e != nil || info.Size() != int64(len(expected)) {
				return "", fs.ErrExist
			}
			actual, e := os.ReadFile(filepath.Join(dest, entry.Name()))
			if e != nil || !bytes.Equal(expected, actual) {
				return "", fs.ErrExist
			}
		}
		return dest, nil
	} else if !os.IsNotExist(e) {
		return "", e
	}
	tmp, err := os.MkdirTemp(root, ".prepare-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	for _, entry := range files {
		data, e := bundle.ReadFile("connected/" + entry.Name())
		if e != nil {
			return "", e
		}
		if e = write(filepath.Join(tmp, entry.Name()), data, 0600); e != nil {
			return "", e
		}
	}
	if err = os.Rename(tmp, dest); err != nil {
		return "", err
	}
	return dest, nil
}
