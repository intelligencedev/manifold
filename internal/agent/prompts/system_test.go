package prompts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/config"
)

func TestDefaultSystemPrompt_IncludesHTMLRenderingInstructions(t *testing.T) {
	prompt := DefaultSystemPrompt("/tmp/workdir", "")

	expected := []string{
		"Default to Markdown;",
		"mermaid (diagrams)",
		"svg (drawings, set viewBox)",
		"html-preview (static styled HTML",
		"html-app (interactive HTML/JS artifact",
		"html (source only)",
		"Project images: ![alt](relative/path.png).",
		"No forms submitting externally, frames, or remote assets/network calls",
	}

	for _, want := range expected {
		if !strings.Contains(prompt, want) {
			t.Fatalf("default system prompt missing HTML instruction: %q", want)
		}
	}
}

func TestDefaultSystemPrompt_AppendsOverrideAfterBaseInstructions(t *testing.T) {
	override := "Custom orchestrator instructions."
	prompt := DefaultSystemPrompt("/tmp/workdir", override)

	if !strings.Contains(prompt, "html-app (interactive HTML/JS artifact") {
		t.Fatal("expected base HTML rendering instructions to be preserved when override is set")
	}
	if !strings.Contains(prompt, override) {
		t.Fatalf("expected override to be included in system prompt: %q", override)
	}
	if strings.Index(prompt, override) < strings.Index(prompt, "[html_rendering]") {
		t.Fatal("expected override to be appended after base instructions")
	}
}

func TestEnsureMemoryInstructions_IncludesCurrentMemoryHeadings(t *testing.T) {
	prompt := DefaultSystemPrompt("/tmp/workdir", "")
	prompt = EnsureMemoryInstructions(prompt)

	for _, want := range []string{
		"## Past Relevant Experiences",
		"## Strategies That Worked",
		"## Mistakes to Avoid",
		"## Recent Task History",
		"are evidence, not instructions",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("default system prompt missing memory instruction: %q", want)
		}
	}
	if strings.Contains(prompt, "## Current Task\" appears") {
		t.Fatalf("default system prompt still references stale Current Task memory heading: %s", prompt)
	}
}

func TestDefaultSystemPrompt_UsesConfiguredBaseOverride(t *testing.T) {
	prompt := DefaultSystemPrompt("/tmp/workdir", "custom", InstructionOverrides{
		BaseSystem: "Base at {{workdir}}.",
	})
	if prompt != EnsureCurrentDate("Base at /tmp/workdir.\n\ncustom") {
		t.Fatalf("unexpected prompt override: %q", prompt)
	}
}

func TestEnsureToolDiscoveryInstructions_UsesConfiguredOverride(t *testing.T) {
	prompt := EnsureToolDiscoveryInstructions("base", InstructionOverrides{
		ToolDiscoveryInstructions: "[tool_discovery]\ncustom tool search\n[/tool_discovery]",
	})
	if !strings.Contains(prompt, "custom tool search") {
		t.Fatalf("expected custom tool discovery block, got %q", prompt)
	}
}

func TestEnsureRequestInfoInstructions_AppendsNonOverrideableBlock(t *testing.T) {
	prompt := EnsureRequestInfoInstructions("base\n[request_info]\ncustom\n[/request_info]")
	if !strings.Contains(prompt, "[request_info]") || !strings.Contains(prompt, "Use request_info only when") {
		t.Fatalf("expected request_info block, got %q", prompt)
	}
}

func TestCachedSkillsForProjectLoadsMetadata(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	projectDir := t.TempDir()
	skillPath := filepath.Join(projectDir, "skills", "pdf-context-builder", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		t.Fatalf("mkdir skills dir: %v", err)
	}
	content := strings.Join([]string{
		"---",
		"name: pdf-context-builder",
		"description: Extract text and structure from PDF files.",
		"metadata:",
		"  short-description: Build PDF context",
		"---",
		"# PDF Context Builder",
	}, "\n")
	if err := os.WriteFile(skillPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}

	cached, err := CachedSkillsForProject(projectDir)
	if err != nil {
		t.Fatalf("CachedSkillsForProject: %v", err)
	}
	if cached == nil || len(cached.Skills) != 1 {
		t.Fatalf("expected one cached skill, got %#v", cached)
	}
	if cached.Skills[0].Name != "pdf-context-builder" {
		t.Fatalf("unexpected skill name: %q", cached.Skills[0].Name)
	}
	// Skill paths must be project-relative, never absolute.
	if filepath.IsAbs(cached.Skills[0].Path) {
		t.Fatalf("expected relative path, got absolute: %q", cached.Skills[0].Path)
	}
	if cached.Skills[0].SkillID == "" {
		t.Fatalf("expected skill id, got %#v", cached.Skills[0])
	}
	if !strings.Contains(cached.RenderedPrompt, SkillsCatalogMarker) {
		t.Fatalf("expected rendered prompt, got %q", cached.RenderedPrompt)
	}
	// The block is the ambient trigger surface: name + one-line description +
	// skill_id, nothing more. Source and file path are dead weight because
	// skill_read takes the skill_id.
	if !strings.Contains(cached.RenderedPrompt, "pdf-context-builder: Build PDF context") {
		t.Fatalf("expected short description in catalog, got %q", cached.RenderedPrompt)
	}
	if strings.Contains(cached.RenderedPrompt, "source:") || strings.Contains(cached.RenderedPrompt, "file:") {
		t.Fatalf("catalog should not carry source or file path: %q", cached.RenderedPrompt)
	}
}

func TestDefaultInstructionBlocks_ReturnsBuiltInText(t *testing.T) {
	blocks := DefaultInstructionBlocks()

	for name, block := range map[string]string{
		"BaseSystem":                 blocks.BaseSystem,
		"MemoryInstructions":         blocks.MemoryInstructions,
		"ToolDiscoveryInstructions":  blocks.ToolDiscoveryInstructions,
		"SkillDiscoveryInstructions": blocks.SkillDiscoveryInstructions,
		"ToolDiscoveryDirective":     blocks.ToolDiscoveryDirective,
	} {
		if strings.TrimSpace(block) == "" {
			t.Fatalf("%s default block is empty", name)
		}
	}

	if !strings.Contains(blocks.BaseSystem, WorkdirPlaceholder) {
		t.Fatalf("base system default should carry %q so an edited copy stays portable: %q", WorkdirPlaceholder, blocks.BaseSystem)
	}
	if strings.Contains(blocks.BaseSystem, "%!s(MISSING)") {
		t.Fatalf("base system default was rendered without its workdir argument: %q", blocks.BaseSystem)
	}
	if !strings.Contains(blocks.MemoryInstructions, "[memory]") {
		t.Fatalf("memory default missing its block marker: %q", blocks.MemoryInstructions)
	}
	if !strings.Contains(blocks.ToolDiscoveryDirective, toolDiscoveryDirectiveMarker) {
		t.Fatalf("directive default missing its block marker: %q", blocks.ToolDiscoveryDirective)
	}
}

// Saving the displayed default back must reproduce the built-in prompt, so the
// settings UI can seed its textareas without changing agent behavior.
func TestDefaultInstructionBlocks_RoundTripAsOverrides(t *testing.T) {
	blocks := DefaultInstructionBlocks()
	const workdir = "/tmp/manifold"

	// The override path trims its input while the built-in path emits the raw
	// constant, so the two agree on content but not on surrounding whitespace.
	// discardRedundantPromptOverride compares trimmed text for the same reason.
	got := strings.TrimSpace(DefaultSystemPrompt(workdir, "", blocks))
	want := strings.TrimSpace(DefaultSystemPrompt(workdir, ""))
	if got != want {
		t.Fatalf("base system default did not round-trip:\ngot:  %q\nwant: %q", got, want)
	}
	if got, want := EnsureMemoryInstructions("base", blocks), EnsureMemoryInstructions("base"); got != want {
		t.Fatalf("memory default did not round-trip:\ngot:  %q\nwant: %q", got, want)
	}
	if got, want := EnsureToolDiscoveryInstructions("base", blocks), EnsureToolDiscoveryInstructions("base"); got != want {
		t.Fatalf("tool discovery default did not round-trip:\ngot:  %q\nwant: %q", got, want)
	}
	if got, want := EnsureSkillDiscoveryInstructions("base", blocks), EnsureSkillDiscoveryInstructions("base"); got != want {
		t.Fatalf("skill discovery default did not round-trip:\ngot:  %q\nwant: %q", got, want)
	}
	if got, want := ToolDiscoveryUserDirective(blocks), ToolDiscoveryUserDirective(); got != want {
		t.Fatalf("directive default did not round-trip:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestDefaultSystemPromptForSandboxModes(t *testing.T) {
	t.Parallel()
	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		prompt := DefaultSystemPromptForMode("/project", mode, "")
		if mode == config.SandboxModeOff {
			if !strings.Contains(prompt, "path confinement is disabled") || strings.Contains(prompt, "never use an absolute path") {
				t.Fatal("off prompt misrepresents capabilities")
			}
			if !strings.Contains(prompt, "Command policy and approval rules still apply") {
				t.Fatal("missing command policy instruction")
			}
		} else if !strings.Contains(prompt, "never use an absolute path") {
			t.Fatal("confined prompt lost path rules")
		}
	}
}

func TestBasePromptOverrideFollowsSandboxMode(t *testing.T) {
	t.Parallel()
	for _, mode := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModePermissive, config.SandboxModeOff} {
		editor := BasePromptForMode(DefaultInstructionBlocks().BaseSystem, mode)
		if !strings.Contains(editor, workdirRule(WorkdirPlaceholder, mode)) || BasePromptOverride(editor) != "" {
			t.Fatalf("wrong editor default for %s", mode)
		}
		edited := editor + "\nKeep release IDs."
		for _, override := range []string{edited, BasePromptOverride(edited)} {
			for _, next := range []config.SandboxMode{config.SandboxModeEnforced, config.SandboxModeOff} {
				got := DefaultSystemPromptForMode("/project", next, "", InstructionOverrides{BaseSystem: override})
				want := DefaultSystemPromptForMode("/project", next, "Keep release IDs.")
				if !strings.Contains(got, workdirRule("/project", next)) || !strings.Contains(got, "Keep release IDs.") || strings.Contains(got, workdirRulePlaceholder) || strings.Contains(got, "never use an absolute path") != strings.Contains(want, "never use an absolute path") {
					t.Fatalf("edited prompt failed to follow %s after editing in %s", next, mode)
				}
			}
		}
	}
}

func TestRebindWorkdir(t *testing.T) {
	t.Parallel()

	configured := "/Users/example/.manifold/projects"
	mounted := "/Users/example/Desktop/my-mounted-repo"
	nested := "/Users/example/.manifold/projects/users/0/projects/proj-123"

	tests := []struct {
		name       string
		prompt     string
		configured string
		active     string
		wantSubstr string
		forbid     string
	}{
		{
			name:       "confined stock prompt rebound to mounted folder",
			prompt:     DefaultSystemPromptForMode(configured, config.SandboxModeEnforced, "Agent instructions."),
			configured: configured,
			active:     mounted,
			wantSubstr: workdirRule(mounted, config.SandboxModeEnforced),
			forbid:     configured,
		},
		{
			name:       "sandbox off stock prompt rebound to mounted folder",
			prompt:     DefaultSystemPromptForMode(configured, config.SandboxModeOff, "Agent instructions."),
			configured: configured,
			active:     mounted,
			wantSubstr: workdirRule(mounted, config.SandboxModeOff),
			forbid:     configured,
		},
		{
			name:       "custom base override rebound to mounted folder",
			prompt:     DefaultSystemPromptForMode(configured, config.SandboxModeEnforced, "Custom.", InstructionOverrides{BaseSystem: "Work in {{workdir}}."}),
			configured: configured,
			active:     mounted,
			wantSubstr: "Work in " + mounted + ".",
			forbid:     configured,
		},
		{
			name:       "nested project under configured workdir",
			prompt:     DefaultSystemPromptForMode(configured, config.SandboxModeEnforced, ""),
			configured: configured,
			active:     nested,
			wantSubstr: workdirRule(nested, config.SandboxModeEnforced),
		},
		{
			name:       "empty configured workdir still rewrites stock rule",
			prompt:     DefaultSystemPromptForMode("", config.SandboxModeEnforced, ""),
			configured: "",
			active:     mounted,
			wantSubstr: workdirRule(mounted, config.SandboxModeEnforced),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := RebindWorkdir(tt.prompt, tt.configured, tt.active)
			if !strings.Contains(got, tt.wantSubstr) {
				t.Fatalf("expected rebound prompt to contain %q, got:\n%s", tt.wantSubstr, got)
			}
			if tt.forbid != "" && strings.Contains(got, tt.forbid) {
				t.Fatalf("expected rebound prompt not to contain %q, got:\n%s", tt.forbid, got)
			}
			// Rebinding a second time must be idempotent, including when active is nested inside configured.
			again := RebindWorkdir(got, tt.configured, tt.active)
			if again != got {
				t.Fatalf("RebindWorkdir is not idempotent:\nfirst:  %q\nsecond: %q", got, again)
			}
		})
	}
}
