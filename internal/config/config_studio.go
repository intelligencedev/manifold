package config

// StudioConfig configures Studio, the DAG-first music production workspace.
// The feature is gated by Enabled; every nested section is safe at its zero
// value once applyStudioDefaults has run.
type StudioConfig struct {
	// Enabled mounts the /api/studio routes.
	//
	// It is a pointer so an unset value can be told apart from an explicit
	// `enabled: false`: Studio is on by default (it is the desktop app's
	// flagship workspace), and an operator who wants it off must say so. Use
	// IsEnabled rather than reading this field.
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	// CrossOriginIsolation sends COOP/COEP from the frontend handler so
	// SharedArrayBuffer is available for engine meters. Off by default in the
	// browser build because COEP can break embedded third-party content; the
	// desktop asset handler opts in on its own.
	CrossOriginIsolation bool                   `yaml:"crossOriginIsolation" json:"crossOriginIsolation"`
	Assets               StudioAssetsConfig     `yaml:"assets" json:"assets"`
	Export               StudioExportConfig     `yaml:"export" json:"export"`
	Generation           StudioGenerationConfig `yaml:"generation" json:"generation"`
	Compose              StudioComposeConfig    `yaml:"compose" json:"compose"`
	Content              StudioContentConfig    `yaml:"content" json:"content"`
	Limits               StudioLimitsConfig     `yaml:"limits" json:"limits"`
	GPU                  StudioGPUConfig        `yaml:"gpu" json:"gpu"`
}

// StudioAssetsConfig bounds the content-addressed asset store.
type StudioAssetsConfig struct {
	// MaxBytes caps a single asset.
	MaxBytes int64 `yaml:"maxBytes" json:"maxBytes"`
	// UploadChunkBytes is the decoded size of one chunk on the chunked upload
	// path. That path exists because the desktop webview hands requests to the
	// asset server through a custom URL scheme that never receives a binary
	// body, so audio is uploaded as base64 in a JSON body.
	UploadChunkBytes int64 `yaml:"uploadChunkBytes" json:"uploadChunkBytes"`
	// PeaksResolutions lists the samples-per-bucket levels precomputed for
	// waveform display, ascending.
	PeaksResolutions []int `yaml:"peaksResolutions" json:"peaksResolutions"`
}

// StudioExportConfig configures mixdown encoding.
type StudioExportConfig struct {
	// FFmpegPath enables MP3/AAC/OGG encoding. Empty auto-detects on the
	// sandbox PATH commandexec uses, which includes /opt/homebrew/bin and
	// /usr/local/bin; a set path is probed too, so a stale value reports those
	// formats unavailable up front instead of failing at export time. ffmpeg
	// runs through commandexec, so it also needs an allow rule under
	// exec.commandRules.
	FFmpegPath string `yaml:"ffmpegPath" json:"ffmpegPath"`
	// DefaultFormat is the preselected mixdown format.
	DefaultFormat string `yaml:"defaultFormat" json:"defaultFormat"`
}

// StudioGenerationConfig configures AI music generation providers.
type StudioGenerationConfig struct {
	// DefaultProvider names the provider used when a request does not pick one.
	DefaultProvider string `yaml:"defaultProvider" json:"defaultProvider"`
	// CacheEnabled memoizes generation results by input hash.
	CacheEnabled bool                   `yaml:"cacheEnabled" json:"cacheEnabled"`
	Providers    []StudioProviderConfig `yaml:"providers" json:"providers"`
}

// StudioProviderConfig describes one generation provider instance.
type StudioProviderConfig struct {
	// ID is the operator-chosen handle referenced by DefaultProvider and by
	// generation requests.
	ID string `yaml:"id" json:"id"`
	// Kind selects the implementation (for example "sidecar", "born",
	// "elevenlabs_music", "stability_audio", "google_lyria").
	Kind string `yaml:"kind" json:"kind"`
	// BaseURL is required by self-hosted kinds such as "sidecar".
	BaseURL string `yaml:"baseURL" json:"baseURL"`
	// APIKey is an inline credential. Prefer APIKeySecret: a Finder-launched
	// desktop app has no shell environment, so ${VAR} expansion yields nothing.
	APIKey string `yaml:"apiKey" json:"apiKey"`
	// APIKeySecret names a NamedSecret holding the credential. When set it wins
	// over APIKey.
	APIKeySecret string `yaml:"apiKeySecret" json:"apiKeySecret"`
	// TokenSecret names a NamedSecret holding a bearer token (sidecar kinds).
	TokenSecret string `yaml:"tokenSecret" json:"tokenSecret"`
}

// StudioComposeConfig configures LLM symbolic composition.
type StudioComposeConfig struct {
	// Model overrides the LLM used for composition. Empty inherits the primary
	// provider and model.
	Model string `yaml:"model" json:"model"`
}

// StudioContentConfig configures downloadable instrument/sample packs.
type StudioContentConfig struct {
	// ManifestURL points at the pack catalog. Empty disables the Content Manager.
	ManifestURL string `yaml:"manifestURL" json:"manifestURL"`
	// CacheDir stores installed packs. Relative paths resolve under workdir;
	// empty uses <workdir>/studio-content.
	CacheDir string `yaml:"cacheDir" json:"cacheDir"`
}

// StudioLimitsConfig bounds per-user job usage.
type StudioLimitsConfig struct {
	MaxConcurrentJobsPerUser int `yaml:"maxConcurrentJobsPerUser" json:"maxConcurrentJobsPerUser"`
	MaxJobSeconds            int `yaml:"maxJobSeconds" json:"maxJobSeconds"`
	JobQueueConcurrency      int `yaml:"jobQueueConcurrency" json:"jobQueueConcurrency"`
}

// StudioGPUConfig controls host-side GPU compute for analysis, peaks and
// offline rendering. See wiki/architecture/compute-placement.md.
type StudioGPUConfig struct {
	// Enabled allows Studio to use the GPU. It is a pointer because the default
	// is true: a bare bool cannot distinguish an absent key from an explicit
	// "false", so `gpu: {enabled: false}` would be silently re-enabled by
	// defaulting. Nil means unset, which GPUEnabled reads as true. Every GPU
	// path has a CPU sibling, so disabling only costs speed.
	Enabled *bool `yaml:"enabled" json:"enabled"`
	// AllowSoftwareAdapter permits a CPU-emulated adapter. Off by default: an
	// emulated GPU is slower than the tuned CPU path, so falling back beats
	// "succeeding" on a software rasterizer. Useful for support triage.
	AllowSoftwareAdapter bool `yaml:"allowSoftwareAdapter" json:"allowSoftwareAdapter"`
}

// GPUEnabled reports whether Studio may use host GPU compute. Unset means yes.
func (c StudioConfig) GPUEnabled() bool {
	return c.GPU.Enabled == nil || *c.GPU.Enabled
}

// studioExportFormats are the mixdown containers Studio can be asked to
// default to. Availability at runtime additionally depends on ffmpeg for the
// lossy formats; that is reported by /api/studio/status, not by validation.
var studioExportFormats = map[string]struct{}{
	"wav":  {},
	"flac": {},
	"mp3":  {},
	"aac":  {},
	"ogg":  {},
}

// IsEnabled reports whether Studio should mount its routes. An unset value
// means enabled; only an explicit `studio.enabled: false` turns it off.
func (c StudioConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}
