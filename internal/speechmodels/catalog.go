// Package speechmodels downloads, verifies, reports and removes the on-device
// speech models the desktop app manages for the user. Nothing here loads a
// model: callers ask for the folder of a verified install.
package speechmodels

import "strings"

// File is one pinned artifact of a model. Size and SHA256 come from the
// publisher's LFS metadata at Revision; a download that differs is discarded.
type File struct {
	Path   string
	Size   int64
	SHA256 string
}

// Model is a downloadable model at an immutable revision.
type Model struct {
	ID       string
	Name     string
	Repo     string
	Revision string
	Files    []File
}

// DefaultModel is used when the transcription settings name no model.
const DefaultModel = "moonshine-base"

// The tokenizer is identical in both repositories.
var moonshineTokenizer = File{"tokenizer.json", 3761754, "7b913404bdd039af4756783218af4440bc07fb7d6d8258d677e34f95b3ec416f"}

var catalog = []Model{
	{
		ID:       "moonshine-tiny",
		Name:     "Moonshine Tiny (English, faster)",
		Repo:     "onnx-community/moonshine-tiny-ONNX",
		Revision: "a6da1241cd305dcd64eab1edbd615f2bb9aabb95",
		Files: []File{
			{"onnx/encoder_model.onnx", 30882331, "cbbf580f703b2af2137e0f6d14cd87f31cc67bd858bfd8715403a9489982d1a5"},
			{"onnx/decoder_model.onnx", 77906761, "19dfea5cba225eb38c0dc7b6e6b9464da6cb46266eab7dbcc8f3d5f9a5f5d79e"},
			{"onnx/decoder_with_past_model.onnx", 73867894, "ebbdfd5dacc138a78ca3904d2305335687dd5dbc4daae09b2a7affaac8149789"},
			moonshineTokenizer,
		},
	},
	{
		ID:       "moonshine-base",
		Name:     "Moonshine Base (English, more accurate)",
		Repo:     "onnx-community/moonshine-base-ONNX",
		Revision: "b1e9b6aae3c3c7298f10c3798393fdf38e8fbbad",
		Files: []File{
			{"onnx/encoder_model.onnx", 80818781, "153e128e7abd64a74ee47f2c3f585c3171c4d46cbb368b032827934c4e01e779"},
			{"onnx/decoder_model.onnx", 165786949, "d957c6418d65baee2842373c6842846c3ed6c9d9fc0ef48d790b110665e18063"},
			{"onnx/decoder_with_past_model.onnx", 154634914, "2d8740fb19673870125ed6f15370dd316c8c43d266e0846a6f456b354cebf169"},
			moonshineTokenizer,
		},
	},
}

// Catalog returns the models the app can install, smallest first.
func Catalog() []Model {
	out := make([]Model, len(catalog))
	for i, m := range catalog {
		m.Files = append([]File(nil), m.Files...)
		out[i] = m
	}
	return out
}

// Lookup resolves a model ID. An empty ID selects DefaultModel.
func Lookup(id string) (Model, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = DefaultModel
	}
	for _, m := range Catalog() {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

// Size is the total download size in bytes.
func (m Model) Size() int64 {
	var n int64
	for _, f := range m.Files {
		n += f.Size
	}
	return n
}

// folder names the install by model and revision so a catalog update never
// adopts files from an older revision.
func (m Model) folder() string { return m.ID + "-" + m.Revision[:8] }

func (m Model) url(base string, f File) string {
	if base == "" {
		base = "https://huggingface.co"
	}
	return strings.TrimRight(base, "/") + "/" + m.Repo + "/resolve/" + m.Revision + "/" + f.Path
}
