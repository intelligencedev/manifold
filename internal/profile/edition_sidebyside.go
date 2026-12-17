//go:build sidebyside && !desktoptest

package profile

// The side-by-side edition is a development build that runs next to an
// installed Manifold. It never opens that app's profile or support folder.
const (
	// DirectoryName is the profile folder in the user's home folder.
	DirectoryName = ".manifold-refactor"
	// SupportName is the app's folder in the platform configuration folder,
	// which holds window state and the unpacked Chrome extension.
	SupportName = "Manifold Refactor"
)
