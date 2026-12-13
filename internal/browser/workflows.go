package browser

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"strings"
)

// RunBatch never expands an approval to all rows. A changed or unapproved row
// fails independently. A loss of certainty halts the remaining submissions.
type RowResult struct {
	Verified bool
	Err      error
}

func (s *Service) RunBatch(ctx context.Context, b Binding, parent string, rows []Command) ([]RowResult, error) {
	if len(rows) == 0 || len(rows) > 32 || parent == "" || !b.Write {
		return nil, Invalid
	}
	results := make([]RowResult, 0, len(rows))
	for i, row := range rows {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		if row.Action != "submit" {
			return results, Invalid
		}
		obs, err := s.Run(ctx, b, fmt.Sprintf("%s/%d", parent, i), row)
		results = append(results, RowResult{obs.Verified, err})
		if err != nil && err != Denied {
			return results, err
		}
	}
	return results, nil
}

// StagePDF accepts bytes from a trusted picker or browser stream. It never
// resolves paths from a tool call. The ID is scoped to this lease.
type Artifact struct {
	ID, Name, SHA256 string
	Size             int
}

var pdfName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,95}\.pdf$`)

func (s *Service) StagePDF(ctx context.Context, b Binding, name string, r io.Reader) (Artifact, error) {
	if _, err := s.get(b); err != nil {
		return Artifact{}, err
	}
	if !pdfName.MatchString(name) || r == nil {
		return Artifact{}, Invalid
	}
	data, err := io.ReadAll(io.LimitReader(r, (12<<20)+1))
	if err != nil || len(data) > 12<<20 || http.DetectContentType(data) != "application/pdf" {
		return Artifact{}, Invalid
	}
	sum := sha256.Sum256(data)
	id, err := s.store(ctx, b, data)
	if err != nil {
		return Artifact{}, err
	}
	return Artifact{id, name, hex.EncodeToString(sum[:]), len(data)}, nil
}

// ExportPDF is a host-only action, after explicit user selection. Exclusive
// creation refuses existing files and symlinks. No launch or auto-open.
func (s *Service) ExportPDF(ctx context.Context, b Binding, root *os.Root, a Artifact, approved string) error {
	if root == nil || !pdfName.MatchString(a.Name) || approved != b.ArtifactDigest(a) {
		return Denied
	}
	data, err := s.Evidence(ctx, b, a.ID)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if len(data) != a.Size || hex.EncodeToString(sum[:]) != a.SHA256 || http.DetectContentType(data) != "application/pdf" {
		return Invalid
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	file, err := root.OpenFile(a.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Denied
	}
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		_ = root.Remove(a.Name)
		return Unavailable
	}
	return nil
}
func (b Binding) ArtifactDigest(a Artifact) string { return digest([]any{b, a}) }

// Geometry is obtained by a driver hit test, never by interpreting agent text.
// The target and all geometry must be checked again at action time.
type Geometry struct {
	Document, Frame, Target, ImageSHA256 string
	Width, Height, ScrollX, ScrollY      int
	Scale                                float64
	Occluded                             bool
}

func (g Geometry) valid() bool {
	sum, err := hex.DecodeString(g.ImageSHA256)
	return err == nil && len(sum) == 32 && g.Document != "" && g.Frame != "" && g.Target != "" && !g.Occluded && g.Width > 0 && g.Height > 0 && g.Width <= 32000000/g.Height && g.Scale > 0 && !math.IsInf(g.Scale, 0)
}
func (g Geometry) Ground(fresh Geometry, x, y int) (Command, error) {
	if g != fresh || !g.valid() || x < 0 || y < 0 || x >= g.Width || y >= g.Height || strings.TrimSpace(g.Target) == "" {
		return Command{}, Stale
	}
	c := Command{Action: "click", Document: g.Document, Ref: digest([]any{g, x, y})}
	return c, nil
}
