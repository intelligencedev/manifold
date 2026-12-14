//go:build !dev && (forge || production)

package webui

import (
	"embed"
	"io/fs"
)

const embeddedDistDir = "dist"

// Embed all top-level files and assets. Packaged apps are built with the
// production tag, so one without a built frontend does not compile. The forge
// tag embeds the same files in unpackaged builds.
// Note: files beginning with '_' are excluded by default in embed patterns.
// If Vite generates underscore-prefixed files, add dist/assets/_* pattern.
//
//go:embed dist/* dist/assets/*
var embeddedDist embed.FS

func frontendFS() (fs.FS, error) {
	return fs.Sub(embeddedDist, embeddedDistDir)
}
