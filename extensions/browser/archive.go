package chromebundle

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
)

// VerifyArchive checks the packaged companion against the exact files that
// Install will extract, including the manifest. Do not normalize ZIP paths.
func VerifyArchive(path string) error {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer func() { _ = archive.Close() }()
	files, err := bundle.ReadDir("connected")
	if err != nil {
		return err
	}
	entries := make(map[string]*zip.File, len(files))
	for _, file := range archive.File {
		if entries[file.Name] != nil {
			return fmt.Errorf("duplicate file %q", file.Name)
		}
		if !file.Mode().IsRegular() {
			return fmt.Errorf("non-regular file %q", file.Name)
		}
		entries[file.Name] = file
	}
	var issues []error
	for _, file := range files {
		name := file.Name()
		want, err := bundle.ReadFile("connected/" + name)
		if err != nil {
			return err
		}
		entry := entries[name]
		delete(entries, name)
		if entry == nil || entry.UncompressedSize64 != uint64(len(want)) {
			issues = append(issues, fmt.Errorf("%s is missing or stale", name))
			continue
		}
		r, err := entry.Open()
		if err != nil {
			return err
		}
		got, readErr := io.ReadAll(io.LimitReader(r, int64(len(want))+1))
		closeErr := r.Close()
		if readErr != nil || closeErr != nil || !bytes.Equal(got, want) {
			issues = append(issues, fmt.Errorf("%s is missing or stale", name))
			continue
		}
	}
	for name := range entries {
		issues = append(issues, fmt.Errorf("unexpected file %q", name))
	}
	return errors.Join(issues...)
}
