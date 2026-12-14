package skills

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestDefaultCacheInvalidatesOnlyOneProject(t *testing.T) {
	project := t.TempDir()
	cache := DefaultCache()
	require.Same(t, cache, DefaultCache())
	other := project + ":copy"
	t.Cleanup(func() { cache.Invalidate(project); cache.Invalidate(other) })
	calls := 0
	load := func() (*CachedSkills, error) { calls++; return &CachedSkills{RenderedPrompt: "local"}, nil }
	for _, key := range []string{project, other} {
		_, err := cache.GetOrLoad(key, 1, 1, load)
		require.NoError(t, err)
	}
	InvalidateCacheForProject(project)
	for _, key := range []string{project, other} {
		_, err := cache.GetOrLoad(key, 1, 1, load)
		require.NoError(t, err)
	}
	require.Equal(t, 3, calls)
}

func TestSkillLoadFinishingAfterInvalidation(t *testing.T) {
	t.Parallel()
	cache := NewCache()
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := cache.GetOrLoad("p", 1, 1, func() (*CachedSkills, error) {
			close(started)
			<-release
			return &CachedSkills{RenderedPrompt: "old"}, nil
		})
		done <- err
	}()
	<-started
	cache.Invalidate("p")
	close(release)
	require.NoError(t, <-done)
	unavailable := errors.New("missing")
	_, err := cache.GetOrLoad("p", 1, 1, func() (*CachedSkills, error) { return nil, unavailable })
	require.ErrorIs(t, err, unavailable)
	fresh, err := cache.GetOrLoad("p", 1, 1, func() (*CachedSkills, error) { return &CachedSkills{RenderedPrompt: "fresh"}, nil })
	require.NoError(t, err)
	require.Equal(t, "fresh", fresh.RenderedPrompt)
}

func TestInstructionsUseCurrentBoundedBody(t *testing.T) {
	t.Parallel()
	_, err := Instructions(Metadata{})
	require.Error(t, err)
	md := Metadata{SkillDir: t.TempDir()}
	_, err = Instructions(md)
	require.ErrorIs(t, err, os.ErrNotExist)
	for _, tc := range []struct{ raw, want string }{
		{"---\nname: demo\n---\n New instructions ", "New instructions"},
		{"Edited", "Edited"}, {"---\nname: no ending", ""},
		{strings.Repeat("a", maxInstructionsBytes-1) + "界", strings.Repeat("a", maxInstructionsBytes-1)},
	} {
		require.NoError(t, os.WriteFile(filepath.Join(md.SkillDir, "SKILL.md"), []byte(tc.raw), 0600))
		got, err := Instructions(md)
		require.NoError(t, err)
		require.True(t, utf8.ValidString(got))
		require.Equal(t, tc.want, got)
	}
}
