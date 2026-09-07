package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestApplyStudioDefaults pins the zero-value defaults every Studio consumer
// relies on. A zero StudioConfig must come out of applyDefaults fully usable so
// operators only set what they want to change.
func TestApplyStudioDefaults(t *testing.T) {
	t.Parallel()

	cfg := &Config{}
	applyStudioDefaults(cfg)

	studio := cfg.Studio
	require.Equal(t, int64(512*1024*1024), studio.Assets.MaxBytes)
	require.Equal(t, int64(8*1024*1024), studio.Assets.UploadChunkBytes)
	require.Equal(t, []int{256, 2048, 16384}, studio.Assets.PeaksResolutions)
	require.Equal(t, "wav", studio.Export.DefaultFormat)
	require.Equal(t, 2, studio.Limits.MaxConcurrentJobsPerUser)
	require.Equal(t, 900, studio.Limits.MaxJobSeconds)
	require.Equal(t, 2, studio.Limits.JobQueueConcurrency)

	// GPU is on by default; software adapters are rejected because an emulated
	// GPU is slower than the tuned CPU path (see wiki/architecture/compute-placement.md).
	require.True(t, studio.GPUEnabled())
	require.False(t, studio.GPU.AllowSoftwareAdapter)

	// Cross-origin isolation stays off for the browser build; the desktop asset
	// handler opts in on its own.
	require.False(t, studio.CrossOriginIsolation)
}

// TestApplyStudioDefaultsPreservesOperatorValues verifies defaults never clobber
// an explicit setting.
func TestApplyStudioDefaultsPreservesOperatorValues(t *testing.T) {
	t.Parallel()

	cfg := &Config{Studio: StudioConfig{
		Assets: StudioAssetsConfig{
			MaxBytes:         1024,
			UploadChunkBytes: 512,
			PeaksResolutions: []int{128},
		},
		Export: StudioExportConfig{DefaultFormat: "flac"},
		Limits: StudioLimitsConfig{
			MaxConcurrentJobsPerUser: 7,
			MaxJobSeconds:            11,
			JobQueueConcurrency:      3,
		},
	}}
	applyStudioDefaults(cfg)

	require.Equal(t, int64(1024), cfg.Studio.Assets.MaxBytes)
	require.Equal(t, int64(512), cfg.Studio.Assets.UploadChunkBytes)
	require.Equal(t, []int{128}, cfg.Studio.Assets.PeaksResolutions)
	require.Equal(t, "flac", cfg.Studio.Export.DefaultFormat)
	require.Equal(t, 7, cfg.Studio.Limits.MaxConcurrentJobsPerUser)
	require.Equal(t, 11, cfg.Studio.Limits.MaxJobSeconds)
	require.Equal(t, 3, cfg.Studio.Limits.JobQueueConcurrency)
}

// TestApplyStudioDefaultsRunsInApplyDefaults guards the wiring: a Studio default
// that is not reachable from applyDefaults is invisible to the real loader.
func TestApplyStudioDefaultsRunsInApplyDefaults(t *testing.T) {
	t.Parallel()

	cfg := &Config{}
	applyDefaults(cfg)

	require.Equal(t, "wav", cfg.Studio.Export.DefaultFormat)
	require.True(t, cfg.Studio.GPUEnabled())
}

// TestStudioGPUEnabledRespectsExplicitFalse is the regression guard for the
// reason GPU.Enabled is a pointer: defaulting must not resurrect a disabled GPU.
func TestStudioGPUEnabledRespectsExplicitFalse(t *testing.T) {
	t.Parallel()

	disabled := false
	cfg := &Config{Studio: StudioConfig{GPU: StudioGPUConfig{Enabled: &disabled}}}
	applyDefaults(cfg)

	require.False(t, cfg.Studio.GPUEnabled())
}

func TestValidateConfigStudio(t *testing.T) {
	t.Parallel()

	defaulted := func(mutate func(*StudioConfig)) StudioConfig {
		cfg := &Config{}
		applyStudioDefaults(cfg)
		if mutate != nil {
			mutate(&cfg.Studio)
		}
		return cfg.Studio
	}

	tests := []struct {
		name    string
		studio  StudioConfig
		wantErr string
	}{
		{
			name:   "defaults are valid",
			studio: defaulted(nil),
		},
		{
			name:   "disabled config skips validation",
			studio: StudioConfig{Enabled: boolPtr(false)},
		},
		{
			name: "negative maxBytes rejected",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Assets.MaxBytes = -1
			}),
			wantErr: "studio.assets.maxBytes",
		},
		{
			name: "chunk larger than max rejected",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Assets.UploadChunkBytes = s.Assets.MaxBytes + 1
			}),
			wantErr: "studio.assets.uploadChunkBytes",
		},
		{
			name: "unknown export format rejected",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Export.DefaultFormat = "midi"
			}),
			wantErr: "studio.export.defaultFormat",
		},
		{
			name: "empty peaks resolutions rejected",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Assets.PeaksResolutions = nil
			}),
			wantErr: "studio.assets.peaksResolutions",
		},
		{
			name: "non-ascending peaks resolutions rejected",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Assets.PeaksResolutions = []int{2048, 256}
			}),
			wantErr: "ascending",
		},
		{
			name: "negative job limit rejected",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Limits.MaxConcurrentJobsPerUser = -1
			}),
			wantErr: "studio.limits.maxConcurrentJobsPerUser",
		},
		{
			name: "provider without id rejected",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Generation.Providers = []StudioProviderConfig{{Kind: "sidecar"}}
			}),
			wantErr: "studio.generation.providers[0].id",
		},
		{
			name: "provider without kind rejected",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Generation.Providers = []StudioProviderConfig{{ID: "local"}}
			}),
			wantErr: "studio.generation.providers[0].kind",
		},
		{
			name: "duplicate provider id rejected",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Generation.Providers = []StudioProviderConfig{
					{ID: "local", Kind: "sidecar"},
					{ID: "local", Kind: "elevenlabs_music"},
				}
			}),
			wantErr: "duplicate",
		},
		{
			name: "valid providers accepted",
			studio: defaulted(func(s *StudioConfig) {
				s.Enabled = boolPtr(true)
				s.Generation.Providers = []StudioProviderConfig{
					{ID: "local", Kind: "sidecar", BaseURL: "http://127.0.0.1:8892/v1"},
					{ID: "eleven", Kind: "elevenlabs_music", APIKeySecret: "elevenlabs-api-key"},
				}
			}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := validateConfigStudio(&Config{Studio: tt.studio})
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// TestValidateConfigStudioRunsInValidateConfig guards the wiring the same way
// TestApplyStudioDefaultsRunsInApplyDefaults does for defaults.
func TestValidateConfigStudioRunsInValidateConfig(t *testing.T) {
	t.Parallel()

	cfg := &Config{}
	applyDefaults(cfg)
	enabled := true
	cfg.Studio.Enabled = &enabled
	cfg.Studio.Export.DefaultFormat = "not-a-format"

	err := validateConfig(cfg)
	require.Error(t, err)
	require.Contains(t, err.Error(), "studio.export.defaultFormat")
}
