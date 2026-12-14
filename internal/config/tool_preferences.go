package config

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"unicode"
)

// ToolDefaults describes the initial tools for a new agent. Discovery can
// activate more tools. An empty list would implicitly enable the browser.
type ToolDefaults struct {
	EnableTools        bool     `json:"enableTools"`
	AllowTools         []string `json:"allowTools"`
	MaxDiscoveredTools int      `json:"maxDiscoveredTools"`
}

func (d ToolDefaults) validate() error {
	if d.MaxDiscoveredTools < 1 || d.MaxDiscoveredTools > 10000 || len(d.AllowTools) == 0 {
		return errors.New("choose initial tools and a positive discovery limit up to 10000")
	}
	seen := make(map[string]bool)
	for _, name := range d.AllowTools {
		if name == "" || len(name) > 512 || strings.TrimSpace(name) != name || strings.IndexFunc(name, unicode.IsControl) >= 0 || seen[name] {
			return errors.New("choose unique tool names")
		}
		seen[name] = true
	}
	return nil
}

func validateCodeQA(v CodeQAConfig) error {
	// Accept the same portable project-relative path on both desktop hosts.
	if dir := v.ArtifactDir; dir != "" && (dir == "." || strings.ContainsAny(dir, ":\\") || strings.TrimSpace(dir) != dir || !fs.ValidPath(dir) || !filepath.IsLocal(dir) || strings.IndexFunc(dir, unicode.IsControl) >= 0) {
		return errors.New("use a project-relative artifact directory")
	}
	for _, n := range []int{v.MaxConcurrentRuns, v.MaxGateParallelism, v.MaxJudgeParallelism} {
		if n < 0 || n > 1024 {
			return errors.New("invalid code quality parallelism")
		}
	}
	if v.DefaultMaxDiffBytes < 0 || v.DefaultMaxChangedFiles < 0 || !(v.AcceptThreshold >= 0 && v.AcceptThreshold <= 1 && v.MinConfidence >= 0 && v.MinConfidence <= 1) {
		return errors.New("invalid code quality limits")
	}
	for _, list := range [][]string{v.AllowedCommands, v.HighRiskGlobs, v.ForbiddenGlobs} {
		if list != nil && len(list) == 0 {
			return errors.New("retain at least one code quality rule in each list")
		}
		for _, s := range list {
			if strings.TrimSpace(s) == "" || strings.IndexFunc(s, unicode.IsControl) >= 0 {
				return errors.New("invalid code quality rule")
			}
		}
	}
	return nil
}
