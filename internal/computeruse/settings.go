package computeruse

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SettingsFileName is the JSON file stored in the profile directory beside desktop-operations.db.
const SettingsFileName = "computer-use-settings.json"

// ErrConflictingFlags reports mutually exclusive computer-use flags.
var ErrConflictingFlags = errors.New("foreground watch mode and virtual display isolation cannot both be enabled")

// Settings holds persisted user preferences for native computer-use flags.
type Settings struct {
	Enabled         bool `json:"enabled"`
	Foreground      bool `json:"foreground"`
	VirtualDisplay  bool `json:"virtualDisplay"`
	AllowSelf       bool `json:"allowSelf"`
	DecisionsFirst  bool `json:"decisionsFirst"`
	DecisionsShadow bool `json:"decisionsShadow"`
	// DecisionsView is what the selector sees besides text: "", "screenshot" or "video".
	DecisionsView string `json:"decisionsView"`
	// VisionProfileID optionally routes Computer Use desktop vision steps to a
	// configured llama.cpp-omni Realtime profile instead of the active chat agent.
	VisionProfileID string `json:"visionProfileId,omitempty"`
	DryRun          bool   `json:"dryRun"`
}

// SettingsState pairs saved preferences with current runtime state for the Settings UI.
type SettingsState struct {
	Saved           Settings `json:"saved"`
	RunningEnabled  bool     `json:"runningEnabled"`
	RestartRequired bool     `json:"restartRequired"`
	Conflict        string   `json:"conflict,omitempty"`
}

// ValidateSettings rejects mutually exclusive computer-use flag combinations.
func ValidateSettings(s Settings) error {
	if s.Foreground && s.VirtualDisplay {
		return ErrConflictingFlags
	}
	if !validView(s.DecisionsView) {
		return fmt.Errorf("unknown decisions view %q", s.DecisionsView)
	}
	return nil
}

// ResolveSettingsConflict checks whether conflicting flags are set and returns
// the effective settings (foreground wins over virtual display) plus a notice.
func ResolveSettingsConflict(s Settings) (Settings, string) {
	if s.Foreground && s.VirtualDisplay {
		s.VirtualDisplay = false
		return s, "Foreground watch mode and virtual display isolation conflict; foreground watch mode takes precedence."
	}
	return s, ""
}

// LoadSettings reads persisted settings from path, returning defaults when missing.
func LoadSettings(path string) (Settings, error) {
	var s Settings
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return s, fmt.Errorf("read computer-use settings: %w", err)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return Settings{}, fmt.Errorf("parse computer-use settings: %w", err)
	}
	return s, nil
}

// SaveSettings validates and atomically persists settings to path, then applies
// the live runtime flags (Foreground, VirtualDisplay, AllowSelf).
func SaveSettings(path string, s Settings) error {
	if err := ValidateSettings(s); err != nil {
		return err
	}
	if path == "" {
		return errors.New("computer-use settings path is not configured")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create settings dir: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode computer-use settings: %w", err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".computer-use-settings-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp settings file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp settings file: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp settings file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp settings file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace computer-use settings: %w", err)
	}
	cleanup = false
	ApplyRuntimeFlags(s)
	return nil
}
