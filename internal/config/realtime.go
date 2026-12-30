package config

// RealtimeConfig holds user preferences and saved profiles for Manifold's
// Realtime voice & multimodal view.
type RealtimeConfig struct {
	// Mode selects the default Realtime view engine: "cascaded" (default) or "native".
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty"`
	// ActiveProfileID selects the default profile when Mode is "native".
	ActiveProfileID string `yaml:"activeProfileId,omitempty" json:"activeProfileId,omitempty"`
	// Profiles lists saved native full-duplex realtime model configurations.
	Profiles []RealtimeProfile `yaml:"profiles,omitempty" json:"profiles,omitempty"`
}

// RealtimeProfile describes one configurable native full-duplex multimodal
// realtime model endpoint and its session parameters.
type RealtimeProfile struct {
	ID                             string `yaml:"id" json:"id"`
	Name                           string `yaml:"name" json:"name"`
	Adapter                        string `yaml:"adapter" json:"adapter"`
	Endpoint                       string `yaml:"endpoint" json:"endpoint"`
	Model                          string `yaml:"model,omitempty" json:"model,omitempty"`
	Voice                          string `yaml:"voice,omitempty" json:"voice,omitempty"`
	APIKeySecret                   string `yaml:"apiKeySecret,omitempty" json:"apiKeySecret,omitempty"`
	DuplexMode                     string `yaml:"duplexMode,omitempty" json:"duplexMode,omitempty"`
	InputMode                      string `yaml:"inputMode,omitempty" json:"inputMode,omitempty"`
	UseTTS                         bool   `yaml:"useTts" json:"useTts"`
	GenerateAudio                  bool   `yaml:"generateAudio" json:"generateAudio"`
	FCDuplex                       bool   `yaml:"fcDuplex" json:"fcDuplex"`
	SystemPrompt                   string `yaml:"systemPrompt,omitempty" json:"systemPrompt,omitempty"`
	InputSampleRate                int    `yaml:"inputSampleRate,omitempty" json:"inputSampleRate,omitempty"`
	OutputSampleRate               int    `yaml:"outputSampleRate,omitempty" json:"outputSampleRate,omitempty"`
	ChunkMs                        int    `yaml:"chunkMs,omitempty" json:"chunkMs,omitempty"`
	InitTimeoutSeconds             int    `yaml:"initTimeoutSeconds,omitempty" json:"initTimeoutSeconds,omitempty"`
	PersistTranscript              *bool  `yaml:"persistTranscript,omitempty" json:"persistTranscript,omitempty"`
	NonSpokenBudgetsWhileListening []int  `yaml:"nonSpokenBudgetsWhileListening,omitempty" json:"nonSpokenBudgetsWhileListening,omitempty"`
	NonSpokenBudgetsWhileSpeaking  []int  `yaml:"nonSpokenBudgetsWhileSpeaking,omitempty" json:"nonSpokenBudgetsWhileSpeaking,omitempty"`
	// ToolPolicy controls tool availability for this realtime profile:
	// "none" (default when empty and ToolAllowList is empty), "any" (all tools),
	// or "allow-list" (only tools listed in ToolAllowList).
	ToolPolicy string `yaml:"toolPolicy,omitempty" json:"toolPolicy,omitempty"`
	// ToolSearch enables Manifold's on-demand tool_search discovery registry
	// whenever ToolPolicy is not "none".
	ToolSearch    bool           `yaml:"toolSearch,omitempty" json:"toolSearch,omitempty"`
	ToolAllowList []string       `yaml:"toolAllowList,omitempty" json:"toolAllowList,omitempty"`
	ExtraParams   map[string]any `yaml:"extraParams,omitempty" json:"extraParams,omitempty"`
}

// EffectiveToolPolicy resolves ToolPolicy with backward compatibility for
// profiles that only saved ToolAllowList.
func (p RealtimeProfile) EffectiveToolPolicy() string {
	switch p.ToolPolicy {
	case "none", "any", "allow-list":
		return p.ToolPolicy
	default:
		if len(p.ToolAllowList) > 0 {
			return "allow-list"
		}
		return "none"
	}
}

// ShouldPersistTranscript reports whether spoken turns should be saved into
// the active Manifold chat session (defaults to true).
func (p RealtimeProfile) ShouldPersistTranscript() bool {
	if p.PersistTranscript == nil {
		return true
	}
	return *p.PersistTranscript
}
