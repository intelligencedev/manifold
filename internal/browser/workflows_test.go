package browser

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorkflows(t *testing.T) {
	t.Run("draft-and-batch", func(t *testing.T) {
		l := fixture(t)
		rows := make([]Command, 5)
		for i := range rows {
			rows[i] = draft
			rows[i].Values = []string{fmt.Sprint(i), "42"}
			if i < 3 {
				l.approve(rows[i])
			}
		}
		rows[1].Values[0] = "mutated"
		for j := 0; j < 2; j++ {
			result, err := l.svc.RunBatch(l.ctx, l.b, "batch", rows)
			require.NoError(t, err)
			require.Len(t, result, 5)
			for i, r := range result {
				require.Equal(t, i == 0 || i == 2, r.Verified)
			}
			require.Equal(t, []Command{rows[0], rows[2]}, l.f.calls)
			l.restart()
		}
	})
	t.Run("file-handling", func(t *testing.T) {
		l := fixture(t)
		dir := t.TempDir()
		root, e := os.OpenRoot(dir)
		require.NoError(t, e)
		defer root.Close()
		pdf := []byte("%PDF-1.4\nfixture\n%%EOF")
		for _, bad := range []string{"../out.pdf", "x.js", "/tmp/out.pdf", "a/b.pdf", "file.pdf.exe"} {
			_, e := l.svc.StagePDF(l.ctx, l.b, bad, bytes.NewReader(pdf))
			require.Error(t, e)
		}
		_, e = l.svc.StagePDF(l.ctx, l.b, "safe.pdf", strings.NewReader("not pdf"))
		require.Error(t, e)
		a, e := l.svc.StagePDF(l.ctx, l.b, "safe.pdf", bytes.NewReader(pdf))
		require.NoError(t, e)
		require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(pdf)), a.SHA256)
		require.Error(t, l.svc.ExportPDF(l.ctx, l.b, root, a, ""))
		require.NoError(t, l.svc.ExportPDF(l.ctx, l.b, root, a, l.b.ArtifactDigest(a)))
		require.Error(t, l.svc.ExportPDF(l.ctx, l.b, root, a, l.b.ArtifactDigest(a)))
		saved, e := os.ReadFile(filepath.Join(dir, a.Name))
		require.NoError(t, e)
		require.Equal(t, pdf, saved)
		a.Name = "link.pdf"
		require.NoError(t, os.Symlink("safe.pdf", filepath.Join(dir, a.Name)))
		require.Error(t, l.svc.ExportPDF(l.ctx, l.b, root, a, l.b.ArtifactDigest(a)))
		require.NoError(t, l.svc.Revoke(l.ctx, owner.User, owner.Chat))
		_, e = l.svc.Evidence(l.ctx, l.b, a.ID)
		require.Error(t, e)
	})
	t.Run("visual-grounding", func(t *testing.T) {
		l := fixture(t)
		g := Geometry{"doc", "top", "chart", strings.Repeat("a", 64), 100, 100, 0, 0, 1, false}
		for i := 0; i < 3; i++ {
			changed := g
			switch i {
			case 0:
				changed.Scale = 2
			case 1:
				changed.ScrollY = 33
			case 2:
				changed.Occluded = true
			}
			_, err := g.Ground(changed, 40, 40)
			require.ErrorIs(t, err, Stale)
		}
		c, e := g.Ground(g, 40, 40)
		require.NoError(t, e)
		_, e = l.run("tap", c)
		require.ErrorIs(t, e, Denied)
		l.approve(c)
		o, e := l.run("tap", c)
		require.NoError(t, e)
		require.True(t, o.Verified)
		require.Len(t, l.f.calls, 1)
	})
}
