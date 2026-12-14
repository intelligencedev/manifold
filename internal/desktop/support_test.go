package desktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/observability"
)

func TestDiagnosticsSaveOnlyTheReviewedReport(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	ctx := t.Context()
	r := observability.NewDesktopRecorder(home)
	defer r.Shutdown(context.Background())
	d := NewDiagnostics(nil, r)
	status, err := d.History(ctx, "status", 0, false)
	require.NoError(t, err)
	require.True(t, status.Available)
	_, err = d.Save(ctx, "")
	require.Error(t, err)
	doc, err := d.Preview(ctx, "24h")
	require.NoError(t, err)
	_, err = d.Save(ctx, "arbitrary data")
	require.Error(t, err)
	d.saveAs = func() (string, error) { return "", nil }
	saved, err := d.Save(ctx, doc)
	require.NoError(t, err)
	require.False(t, saved)
	path := filepath.Join(home, "support.json")
	d.saveAs = func() (string, error) { return path, nil }
	saved, err = d.Save(ctx, doc)
	require.NoError(t, err)
	require.True(t, saved)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, doc, string(got))
	_, err = d.Save(ctx, doc)
	require.Error(t, err)
	doc, err = d.Preview(ctx, "1h")
	require.NoError(t, err)
	_, err = d.Save(ctx, doc)
	require.Error(t, err)
	got2, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, got, got2)
	_, err = d.History(ctx, "clear", 0, false)
	require.NoError(t, err)
	d.saveAs = func() (string, error) { t.Fatal("stale dialog"); return "", nil }
	_, err = d.Save(ctx, doc)
	require.Error(t, err)
	_, err = NewDiagnostics(nil, nil).History(ctx, "status", 0, false)
	require.Error(t, err)
}
