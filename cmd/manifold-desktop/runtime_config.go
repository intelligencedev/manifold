package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/joho/godotenv"

	"manifold/internal/desktop"
)

const (
	mcpConfigEnvironment  = "MCP_CONFIG"
	mcpEnvFileEnvironment = "MANIFOLD_MCP_ENV_FILE"
)

func configureDesktopRuntime(executable string) error {
	if err := desktop.EnrichProcessPATH(); err != nil {
		log.Printf("enrich desktop PATH: %v", err)
	}
	mcpConfigPath := strings.TrimSpace(os.Getenv(mcpConfigEnvironment))
	if strings.TrimSpace(os.Getenv(mcpConfigEnvironment)) == "" {
		if path := firstExistingFile(desktopMCPConfigCandidates(executable)); path != "" {
			if err := os.Setenv(mcpConfigEnvironment, path); err != nil {
				return fmt.Errorf("set desktop MCP configuration: %w", err)
			}
			mcpConfigPath = path
		}
	}
	if mcpConfigPath == "" {
		return nil
	}
	mcpEnvPath := strings.TrimSpace(os.Getenv(mcpEnvFileEnvironment))
	if mcpEnvPath == "" {
		mcpEnvPath = firstExistingFile(desktopEnvFileCandidates(executable))
	}
	if mcpEnvPath != "" {
		if err := loadReferencedMCPEnvironment(mcpConfigPath, mcpEnvPath); err != nil {
			return fmt.Errorf("load desktop MCP environment: %w", err)
		}
	}
	return nil
}

// mcpSecretSource supplies MCP secret values by environment-variable name. It is
// satisfied by the encrypted credential store the desktop host already owns.
type mcpSecretSource interface {
	Load(name string) (string, bool, error)
}

// resolveDesktopMCPSecrets sets any ${VAR} referenced by the MCP config that is
// not already present in the process environment, sourcing values from the
// encrypted credential store. Existing environment values always win, matching
// the .env behavior. Best-effort per variable: a store error skips that name.
func resolveDesktopMCPSecrets(mcpConfigPath string, source mcpSecretSource) error {
	if mcpConfigPath == "" || source == nil {
		return nil
	}
	data, err := os.ReadFile(mcpConfigPath)
	if err != nil {
		return err
	}
	for _, match := range environmentReferencePattern.FindAllStringSubmatch(string(data), -1) {
		if len(match) != 2 {
			continue
		}
		name := match[1]
		if _, exists := os.LookupEnv(name); exists {
			continue
		}
		value, found, loadErr := source.Load(name)
		if loadErr != nil || !found || value == "" {
			continue
		}
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	return nil
}

func desktopMCPConfigCandidates(executable string) []string {
	candidates := make([]string, 0, 3)
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".manifold", "mcp.yaml"))
	}
	if resources := desktopResourcesDir(executable); resources != "" {
		candidates = append(candidates, filepath.Join(resources, "mcp.yaml"))
	}
	if root := desktopDevelopmentRoot(executable); root != "" {
		candidates = append(candidates, filepath.Join(root, "mcp.yaml"))
	}
	return candidates
}

func desktopEnvFileCandidates(executable string) []string {
	candidates := make([]string, 0, 2)
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".manifold", ".env"))
	}
	if root := desktopDevelopmentRoot(executable); root != "" {
		candidates = append(candidates, filepath.Join(root, ".env"))
	}
	return candidates
}

func desktopResourcesDir(executable string) string {
	executable = strings.TrimSpace(executable)
	if executable == "" {
		return ""
	}
	macOSDir := filepath.Dir(executable)
	contentsDir := filepath.Dir(macOSDir)
	if filepath.Base(macOSDir) != "MacOS" || filepath.Base(contentsDir) != "Contents" {
		return ""
	}
	return filepath.Join(contentsDir, "Resources")
}

func desktopDevelopmentRoot(executable string) string {
	dir := filepath.Dir(strings.TrimSpace(executable))
	for range 8 {
		if fileExists(filepath.Join(dir, "go.mod")) && fileExists(filepath.Join(dir, "mcp.yaml")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func firstExistingFile(paths []string) string {
	for _, path := range paths {
		if fileExists(path) {
			return path
		}
	}
	return ""
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

var environmentReferencePattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func loadReferencedMCPEnvironment(mcpConfigPath, envPath string) error {
	configData, err := os.ReadFile(mcpConfigPath)
	if err != nil {
		return err
	}
	values, err := godotenv.Read(envPath)
	if err != nil {
		return err
	}
	for _, match := range environmentReferencePattern.FindAllStringSubmatch(string(configData), -1) {
		if len(match) != 2 {
			continue
		}
		name := match[1]
		if _, exists := os.LookupEnv(name); exists {
			continue
		}
		if value, found := values[name]; found {
			if err := os.Setenv(name, value); err != nil {
				return err
			}
		}
	}
	return nil
}
