package agentd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"manifold/internal/config"
	"manifold/internal/persistence/databases"
)

const legacyLimit = 256 << 10

// Only a path from the launch reader or a native dialog reaches this function.
// Reopen at commit and compare the digest instead of retaining plaintext.
func readLegacy(path string) ([]byte, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if !filepath.IsAbs(path) || (ext != ".yaml" && ext != ".yml") {
		return nil, errSetupInvalid
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, errSetupRead
	}
	defer root.Close()
	name := filepath.Base(path)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > legacyLimit {
		return nil, errSetupInvalid
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, errSetupRead
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errSetupRead
	}
	data, err := io.ReadAll(io.LimitReader(file, legacyLimit+1))
	if err != nil || len(data) == 0 || len(data) > legacyLimit {
		return nil, errSetupInvalid
	}
	return data, nil
}

// Decode a limited set of values without running the launch loader, resolving
// environment references, opening a database or activating a provider.
type legacyLimits struct {
	Budgets legacyBudgets `yaml:",inline"`
	Auth    struct {
		Enabled bool `yaml:"enabled"`
	} `yaml:"auth"`
	Databases config.DBConfig `yaml:"databases"`
	LogLevel  *string         `yaml:"logLevel"`
	MaxSteps  *int            `yaml:"maxSteps"`
	Parallel  *int            `yaml:"maxToolParallelism"`
	Exec      struct {
		Sandbox *config.ExecSandboxConfig `yaml:"sandbox"`
	} `yaml:"exec"`
	Browser struct {
		Enabled *bool `yaml:"enabled"`
		Writes  bool  `yaml:"connectedWrites"`
		Chrome  struct {
			Enabled *bool    `yaml:"enabled"`
			Origins []string `yaml:"origins"`
			Drafts  bool     `yaml:"drafts"`
		} `yaml:"chrome"`
	} `yaml:"browser"`
}

func previewLegacy(path string, baseline legacyPreferences) (*legacyPreferences, error) {
	data, err := readLegacy(path)
	if err != nil || bytes.Contains(data, []byte("${")) {
		return nil, errSetupInvalid
	}
	var limits legacyLimits
	if !decodeLegacy(data, &limits) {
		return nil, errSetupInvalid
	}
	baseline.budgets = limits.Budgets
	b := limits.Browser
	if limits.Budgets == (legacyBudgets{}) && limits.LogLevel == nil && limits.MaxSteps == nil && limits.Parallel == nil && limits.Exec.Sandbox == nil && b.Enabled == nil && b.Chrome.Enabled == nil && len(b.Chrome.Origins) == 0 {
		return nil, errSetupInvalid
	}
	if limits.LogLevel != nil {
		if !validLogLevel(*limits.LogLevel) {
			return nil, errSetupInvalid
		}
		baseline.level = *limits.LogLevel
	}
	e := &baseline.execution
	if limits.MaxSteps != nil {
		e.MaxSteps = *limits.MaxSteps
	}
	if limits.Parallel != nil {
		e.MaxToolParallelism = limits.Parallel
	}
	if s := limits.Exec.Sandbox; s != nil {
		if config.ValidateSandboxMode(*s) != nil {
			return nil, errSetupInvalid
		}
		e.Sandbox = config.MoreRestrictive(config.SandboxMode(e.Sandbox), s.EffectiveMode()).String()
	}
	c := &baseline.chrome
	if b.Enabled != nil && !*b.Enabled || b.Chrome.Enabled != nil && !*b.Chrome.Enabled {
		c.Enabled = false
	}
	c.Drafts = c.Drafts && c.Enabled && b.Writes && b.Chrome.Drafts
	if sites := b.Chrome.Origins; len(sites) > 0 {
		restriction := chromePreferences{Restricted: true, Origins: sites}
		if !restriction.valid() {
			return nil, errSetupInvalid
		}
		if c.Restricted {
			sites = slices.DeleteFunc(sites, func(site string) bool { return !slices.Contains(c.Origins, site) })
			// Empty normally means unrestricted. Never interpret disjoint lists that way.
			if len(sites) == 0 {
				return nil, errSetupInvalid
			}
		}
		c.Restricted, c.Origins = true, sites
	}
	if !c.valid() || !e.valid() {
		return nil, errSetupInvalid
	}
	baseline.path, baseline.digest, baseline.ticket = path, sha256.Sum256(data), uuid.NewString()
	return &baseline, nil
}

// Release the settings lock during OS interaction. Revalidate before
// publishing the preview so a concurrent save wins, including on cancel.
func (a *app) pickLegacy(ctx context.Context, revision uint64) error {
	d := a.desktopSettings
	a.settingsMu.Lock()
	if d.chooseLegacy == nil || d.picking || d.current.Imported || revision != d.current.Revision {
		a.settingsMu.Unlock()
		return errStaleRevision
	}
	d.picking = true
	base := d.launchLimits
	a.settingsMu.Unlock()

	path, err := d.chooseLegacy()
	var selected *legacyPreferences
	if err == nil && path != "" && ctx.Err() == nil {
		selected, err = previewLegacy(path, base)
	}

	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	d.picking = false
	if ctx.Err() != nil || d.current.Imported || d.current.Revision != revision {
		return errStaleRevision
	}
	if err != nil {
		return errSetupInvalid
	}
	if selected != nil {
		d.legacy = selected
	}
	return nil
}

func decodeLegacy(data []byte, limits *legacyLimits) bool {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	return decoder.Decode(limits) == nil && decoder.Decode(new(any)) == io.EOF && !limits.Auth.Enabled && databases.CheckDesktopStorage(limits.Databases) == nil && limits.Budgets.valid()
}
