package agentd

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const bornModelURL = "https://huggingface.co/Supertone/supertonic-3/resolve/3cadd1ee6394adea1bd021217a0e650ede09a323/"

type bornAsset struct {
	path   string
	size   int64
	digest string
}

var bornAssets = []bornAsset{
	{"onnx/duration_predictor.onnx", 3700147, "c3eb91414d5ff8a7a239b7fe9e34e7e2bf8a8140d8375ffb14718b1c639325db"},
	{"onnx/text_encoder.onnx", 36416150, "c7befd5ea8c3119769e8a6c1486c4edc6a3bc8365c67621c881bbb774b9902ff"},
	{"onnx/tts.json", 8253, ""},
	{"onnx/unicode_indexer.json", 277676, ""},
	{"onnx/vector_estimator.onnx", 256534781, "883ac868ea0275ef0e991524dc64f16b3c0376efd7c320af6b53f5b780d7c61c"},
	{"onnx/vocoder.onnx", 101424195, "085de76dd8e8d5836d6ca66826601f615939218f90e519f70ee8a36ed2a4c4ba"},
	{"voice_styles/F1.json", 292046, ""},
	{"voice_styles/F2.json", 292423, ""},
	{"voice_styles/F3.json", 290794, ""},
	{"voice_styles/F4.json", 291808, ""},
	{"voice_styles/F5.json", 291479, ""},
	{"voice_styles/M1.json", 291748, ""},
	{"voice_styles/M2.json", 292055, ""},
	{"voice_styles/M3.json", 290198, ""},
	{"voice_styles/M4.json", 291522, ""},
	{"voice_styles/M5.json", 291469, ""},
}

type bornPreparation struct {
	done     chan struct{}
	received atomic.Int64
	total    int64
	dir      string
	err      error // published by closing done
}

func (p *bornPreparation) Write(b []byte) (int, error) {
	p.received.Add(int64(len(b)))
	return len(b), nil
}

type bornInstaller struct {
	mu     sync.Mutex
	jobs   map[string]*bornPreparation
	source string // optional mirror for isolated tests
}

func bornPreparationDir(configured string) string {
	if dir := resolveBornModelDir(configured); dir != "" {
		return dir
	}
	for _, candidate := range bornModelDirCandidates() {
		if candidate != "" {
			return candidate
		}
	}
	return ""
}

func (i *bornInstaller) prepare(configured string, retry bool) *bornPreparation {
	i.mu.Lock()
	defer i.mu.Unlock()
	dir := bornPreparationDir(configured)
	if p := i.jobs[dir]; p != nil {
		select {
		case <-p.done:
			if p.err == nil || !retry {
				return p
			}
		default:
			return p
		}
	}
	p := &bornPreparation{done: make(chan struct{})}
	for _, a := range bornAssets {
		p.total += a.size
	}
	if i.jobs == nil {
		i.jobs = make(map[string]*bornPreparation)
	}
	i.jobs[dir] = p
	p.dir = dir
	go func() {
		defer close(p.done)
		if p.dir == "" {
			p.err = fmt.Errorf("no local model directory available")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		base := i.source
		if base == "" {
			base = bornModelURL
		}
		p.err = installBornAssets(ctx, p.dir, base, bornAssets, p)
	}()
	return p
}

// Keep custom model sets intact. Publish each verified missing file atomically,
// so retries can reuse completed downloads without mistaking partials for models.
func installBornAssets(ctx context.Context, dir, base string, assets []bornAsset, progress *bornPreparation) error {
	customVoices := len(bornVoices(dir)) > 0
	marker := filepath.Join(dir, ".manifold-installing")
	if _, err := os.Stat(marker); err == nil {
		customVoices = false
	}
	if !customVoices {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if err := os.WriteFile(marker, nil, 0600); err != nil {
			return err
		}
	}
	for _, a := range assets {
		if strings.HasPrefix(a.path, "voice_styles/") && customVoices {
			progress.received.Add(a.size)
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(a.path))
		if info, err := os.Stat(dst); err == nil {
			if !info.Mode().IsRegular() || info.Size() == 0 {
				return fmt.Errorf("invalid model asset %s", dst)
			}
			progress.received.Add(a.size)
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := downloadBornAsset(ctx, dst, base+a.path, a, progress); err != nil {
			return fmt.Errorf("%s: %w", a.path, err)
		}
	}
	if !customVoices {
		return os.Remove(marker)
	}
	return nil
}

func downloadBornAsset(ctx context.Context, dst, url string, a bornAsset, progress io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("model server returned %s", resp.Status)
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h, progress), io.LimitReader(resp.Body, a.size+1))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n != a.size || (a.digest != "" && fmt.Sprintf("%x", h.Sum(nil)) != a.digest) {
		return fmt.Errorf("download failed integrity check")
	}
	return os.Rename(f.Name(), dst)
}

func (a *app) bornPrepareHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	status := map[string]any{"state": "ready"}
	speech := a.speechConfig()
	if strings.EqualFold(strings.TrimSpace(speech.Engine), "born") {
		var p *bornPreparation
		if r.Method == http.MethodPost {
			p = a.bornInstaller.prepare(speech.ModelDir, true)
		} else {
			a.bornInstaller.mu.Lock()
			p = a.bornInstaller.jobs[bornPreparationDir(speech.ModelDir)]
			a.bornInstaller.mu.Unlock()
		}
		if p == nil {
			status["state"] = "idle"
		} else {
			select {
			case <-p.done:
				if p.err != nil {
					status["state"] = "error"
					status["error"] = p.err.Error()
				}
			default:
				status["state"] = "downloading"
				status["received"] = p.received.Load()
				status["total"] = p.total
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, status)
}
