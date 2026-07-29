package main

import (
	"log"

	"manifold/internal/desktop"
)

// configureDesktopRuntime prepares the process environment before the embedded
// backend starts. A Finder-launched .app inherits none of the user's login
// shell, so MCP servers that shell out to docker/npx cannot be found on PATH
// without this.
//
// MCP servers themselves are configured in the Settings UI and stored in the
// encrypted database; there is no config file to discover.
func configureDesktopRuntime() error {
	if err := desktop.EnrichProcessPATH(); err != nil {
		log.Printf("enrich desktop PATH: %v", err)
	}
	return nil
}
