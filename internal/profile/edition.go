//go:build !sidebyside || desktoptest

package profile

// The names of this edition's folders. A build with the sidebyside tag uses
// its own names, so it can run next to this edition without sharing a file.
const (
	// DirectoryName is the profile folder in the user's home folder.
	DirectoryName = ".manifold"
	// SupportName is the app's folder in the platform configuration folder,
	// which holds window state and the unpacked Chrome extension.
	SupportName = "Manifold"
)
