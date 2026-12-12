package config

// BrowserConfig gates first-party routes separately from legacy web tools.
// The zero value has no connections or capabilities. M1 probes run out of process.
type BrowserConfig struct {
	Enabled         bool         `yaml:"enabled" json:"enabled"`
	Headless        BrowserRoute `yaml:"headless" json:"headless"`
	Chrome          BrowserRoute `yaml:"chrome" json:"chrome"`
	Safari          BrowserRoute `yaml:"safari" json:"safari"`
	ConnectedWrites bool         `yaml:"connectedWrites" json:"connectedWrites"`
	VisualActions   bool         `yaml:"visualActions" json:"visualActions"`
}
type BrowserRoute struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

// AllowsRoute checks configuration only. A negotiated capability and lease are
// still required. Unknown routes and a disabled master switch fail closed.
func (c BrowserConfig) AllowsRoute(driver string) bool {
	if !c.Enabled {
		return false
	}
	switch driver {
	case "headless":
		return c.Headless.Enabled
	case "chrome":
		return c.Chrome.Enabled
	case "safari":
		return c.Safari.Enabled
	}
	return false
}
