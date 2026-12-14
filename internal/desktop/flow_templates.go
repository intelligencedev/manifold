package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"manifold/internal/warpp"
)

// FlowTemplates transfers a graph, never a project, published tool or run.
type FlowTemplates struct {
	open, save func() (string, error)
}

// NewFlowTemplates confines both operations to a native file choice.
func NewFlowTemplates(app *application.App) *FlowTemplates {
	return &FlowTemplates{
		open: func() (string, error) {
			paths, err := selectFiles(app, "Open one Flow template", []application.FileFilter{{DisplayName: "Flow template", Pattern: "*.json"}})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			if len(paths) != 1 {
				return "", errTemplate
			}
			return paths[0], nil
		},
		save: func() (string, error) {
			dialog := app.Dialog.SaveFile().SetMessage("Save Flow template").SetFilename("flow-template.json")
			if window, ok := app.Window.GetByName(MainWindow); ok {
				dialog.AttachToWindow(window)
			}
			path, err := dialog.PromptForSingleSelection()
			if isDialogCancelled(err) {
				return "", nil
			}
			return path, err
		},
	}
}

const maxTemplate = 1 << 20

var errTemplate = errors.New("choose one valid Flow template up to 1 MiB")

// Import creates a fresh, unsaved draft. Closing the picker returns no draft.
func (f *FlowTemplates) Import(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, err := f.open()
	if err != nil {
		return "", errTemplate
	}
	if path == "" || ctx.Err() != nil {
		return "", ctx.Err()
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".json") || info.Size() > maxTemplate {
		return "", errTemplate
	}
	file, err := os.Open(path)
	if err != nil {
		return "", errTemplate
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, maxTemplate+1))
	if err != nil {
		return "", errTemplate
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return projectTemplate(b, "flow-"+uuid.NewString())
}

// Export strips free text from the document before prompting for a new file.
func (f *FlowTemplates) Export(ctx context.Context, source string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(source) > maxTemplate {
		return false, errTemplate
	}
	data, err := projectTemplate([]byte(source), "template")
	if err != nil {
		return false, err
	}
	path, err := f.save()
	if err != nil {
		return false, errExport
	}
	if path == "" || ctx.Err() != nil {
		return false, ctx.Err()
	}
	if !strings.EqualFold(filepath.Ext(path), ".json") || writeNewFile(path, data) != nil {
		return false, errExport
	}
	return true, nil
}

type flowFile struct {
	Version  int            `json:"version"`
	Document warpp.Document `json:"document"`
	Canvas   warpp.Canvas   `json:"canvas"`
}

// Use the same allowlist in both directions. A third-party file may contain
// fields a legitimate exporter would never write. Validation against the
// installed tool catalog happens when the user reviews and saves the draft.
func projectTemplate(raw []byte, id string) (string, error) {
	var in flowFile
	if len(raw) > maxTemplate || json.Unmarshal(raw, &in) != nil || in.Version != 1 || len(in.Document.Nodes) == 0 {
		return "", errTemplate
	}
	out := flowFile{Version: 1, Document: warpp.Document{ID: id, Name: id}, Canvas: warpp.Canvas{Nodes: map[string]warpp.CanvasNode{}}}
	for _, p := range in.Document.Inputs {
		if !templateName(p.Name) || !templateType.MatchString(p.Type) {
			return "", errTemplate
		}
		out.Document.Inputs = append(out.Document.Inputs, warpp.PortSpec{Name: p.Name, Type: p.Type, Required: p.Required})
	}
	body, ok := templateBody(warpp.Body{Nodes: in.Document.Nodes, Outputs: in.Document.Outputs}, in.Canvas, out.Canvas, "", 0)
	if !ok {
		return "", errTemplate
	}
	out.Document.Nodes, out.Document.Outputs = body.Nodes, body.Outputs
	b, err := json.Marshal(out)
	if err != nil || len(b) > maxTemplate {
		return "", errTemplate
	}
	return string(b), nil
}

var (
	templateID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	templateType = regexp.MustCompile(`^[A-Za-z0-9_<>.:,-]{1,256}$`)
	templateRef  = regexp.MustCompile(`^[A-Za-z0-9_-]+([.][A-Za-z0-9_-]+)+$`)
)

func templateName(s string) bool {
	return templateID.MatchString(s) && s != "__proto__" && s != "constructor" && s != "prototype"
}

func templateWire(b warpp.Binding) bool {
	if b.HasValue || len(b.From) > 512 || !templateRef.MatchString(b.From) {
		return false
	}
	for part := range strings.SplitSeq(b.From, ".") {
		if !templateName(part) {
			return false
		}
	}
	return true
}

func templateWires(src map[string]warpp.Binding) map[string]warpp.Binding {
	wires := make(map[string]warpp.Binding)
	for name, b := range src {
		if templateName(name) && templateWire(b) {
			wires[name] = b
		}
	}
	return wires
}

func templateInputs(src map[string]warpp.Input) map[string]warpp.Input {
	out := make(map[string]warpp.Input)
	for name, in := range src {
		if !templateName(name) {
			continue
		}
		var next warpp.Input
		if in.One != nil && templateWire(*in.One) {
			next.One = in.One
		}
		for _, b := range in.List {
			if templateWire(b) {
				next.List = append(next.List, b)
			}
		}
		if in.Named != nil {
			next.Named = templateWires(in.Named)
		}
		if next.One != nil || len(next.List) > 0 || len(next.Named) > 0 {
			out[name] = next
		}
	}
	return out
}

func templateBody(src warpp.Body, layout, dest warpp.Canvas, prefix string, depth int) (warpp.Body, bool) {
	if depth > 16 || len(src.Nodes) == 0 {
		return warpp.Body{}, false
	}
	body := warpp.Body{Outputs: templateWires(src.Outputs)}
	seen := make(map[string]bool)
	for _, n := range src.Nodes {
		if !templateName(n.ID) || !templateRef.MatchString(n.Type) || len(n.Type) > 256 || seen[n.ID] {
			return warpp.Body{}, false
		}
		seen[n.ID] = true
		path := prefix + n.ID
		if pos, ok := layout.Nodes[path]; ok {
			dest.Nodes[path] = warpp.CanvasNode{X: pos.X, Y: pos.Y}
		}
		next := warpp.Node{ID: n.ID, Type: n.Type, Inputs: templateInputs(n.Inputs)}
		if n.Body != nil {
			nested, ok := templateBody(*n.Body, layout, dest, path+"::", depth+1)
			if !ok {
				return warpp.Body{}, false
			}
			next.Body = &nested
		}
		body.Nodes = append(body.Nodes, next)
	}
	return body, true
}
