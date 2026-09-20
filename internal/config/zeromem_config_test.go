package config

import (
	"testing"
)

func TestApplyZeroMemDefaultsReadsProviderCredentialWithoutExposingIt(t *testing.T) {
	t.Setenv("TYPESAFE_API_KEY", "typesafe-test-key")
	cfg := &Config{}
	applyZeroMemDefaults(cfg)
	if cfg.Memory.ZeroMem.Mode != "off" || cfg.Memory.ZeroMem.Provider != "typesafe" || cfg.Memory.ZeroMem.ThresholdProfile != "phase1-default" {
		t.Fatalf("unexpected Zero-Mem defaults: %+v", cfg.Memory.ZeroMem)
	}
	if cfg.Memory.ZeroMem.APIKey != "typesafe-test-key" {
		t.Fatalf("expected explicit runtime key from environment, got %q", cfg.Memory.ZeroMem.APIKey)
	}
	if cfg.Memory.ZeroMem.TimeoutMs != defaultZeroMemTimeoutMs {
		t.Fatalf("expected Zero-Mem timeout %dms, got %dms", defaultZeroMemTimeoutMs, cfg.Memory.ZeroMem.TimeoutMs)
	}
}

func TestApplyZeroMemDefaultsMigratesLegacySemanticTimeout(t *testing.T) {
	t.Parallel()
	cfg := &Config{}
	cfg.Memory.ZeroMem.Mode = "active"
	cfg.Memory.ZeroMem.TimeoutMs = 500
	applyZeroMemDefaults(cfg)
	if cfg.Memory.ZeroMem.TimeoutMs != defaultZeroMemTimeoutMs {
		t.Fatalf("expected legacy semantic timeout to migrate to %dms, got %dms", defaultZeroMemTimeoutMs, cfg.Memory.ZeroMem.TimeoutMs)
	}
}

func TestApplyZeroMemDefaultsReadsOpenRouterCredentialAndModel(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "openrouter-test-key")
	cfg := &Config{}
	cfg.Memory.ZeroMem.Provider = "openrouter"
	applyZeroMemDefaults(cfg)
	if cfg.Memory.ZeroMem.APIKey != "openrouter-test-key" {
		t.Fatalf("expected OpenRouter key from environment, got %q", cfg.Memory.ZeroMem.APIKey)
	}
	if cfg.Memory.ZeroMem.Model != "~typesafe/jev-latest" {
		t.Fatalf("expected OpenRouter Jev model, got %q", cfg.Memory.ZeroMem.Model)
	}
}

func TestValidateConfigMemoryRejectsInvalidZeroMemMode(t *testing.T) {
	cfg := &Config{}
	applyZeroMemDefaults(cfg)
	cfg.Memory.ZeroMem.Mode = "sometimes"
	if err := validateConfigMemory(cfg); err == nil {
		t.Fatal("expected invalid Zero-Mem mode to fail validation")
	}
}

func TestValidateConfigMemoryAcceptsOpenRouter(t *testing.T) {
	cfg := &Config{}
	applyDefaults(cfg)
	cfg.Memory.ZeroMem.Provider = "openrouter"
	if err := validateConfigMemory(cfg); err != nil {
		t.Fatalf("expected OpenRouter provider to validate: %v", err)
	}
}
