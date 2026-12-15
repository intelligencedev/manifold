package config

import (
	"errors"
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
