package agentd

import (
	"context"
	"errors"
	"manifold/internal/desktopauth"
	"net/http"
	"os"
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
	{"onnx/tts.json", 8253, "42078d3aef1cd43ab43021f3c54f47d2d75ceb4e75f627f118890128b06a0d09"},
	{"onnx/unicode_indexer.json", 277676, "9bf7346e43883a81f8645c81224f786d43c5b57f3641f6e7671a7d6c493cb24f"},
	{"onnx/vector_estimator.onnx", 256534781, "883ac868ea0275ef0e991524dc64f16b3c0376efd7c320af6b53f5b780d7c61c"},
	{"onnx/vocoder.onnx", 101424195, "085de76dd8e8d5836d6ca66826601f615939218f90e519f70ee8a36ed2a4c4ba"},
	{"voice_styles/F1.json", 292046, "bbdec6ee00231c2c742ad05483df5334cab3b52fda3ba38e6a07059c4563dbc2"},
	{"voice_styles/F2.json", 292423, "7c722c6a72707b1a77f035d67f0d1351ba187738e06f7683e8c72b1df3477fc6"},
	{"voice_styles/F3.json", 290794, "12f6ef2573baa2defa1128069cb59f203e3ab67c92af77b42df8a0e3a2f7c6ab"},
	{"voice_styles/F4.json", 291808, "c2fa764c1225a76dfc3e2c73e8aa4f70d9ee48793860eb34c295fff01c2e032b"},
	{"voice_styles/F5.json", 291479, "45966e73316415626cf41a7d1c6f3b4c70dbc1ba2bee5c1978ef0ce33244fc8d"},
	{"voice_styles/M1.json", 291748, "e35604687f5d23694b8e91593a93eec0e4eca6c0b02bb8ed69139ab2ea6b0a5b"},
	{"voice_styles/M2.json", 292055, "b76cbf62bac707c710cf0ae5aba5e31eea1a6339a9734bfae33ab98499534a50"},
	{"voice_styles/M3.json", 290198, "ea1ac35ccb91b0d7ecad533a2fbd0eec10c91513d8951e3b25fbba99954e159b"},
	{"voice_styles/M4.json", 291522, "ca8eefad4fcd989c9379032ff3e50738adc547eeb5e221b82593a6d7b3bac303"},
	{"voice_styles/M5.json", 291469, "dd22b92740314321f8ae11c5e87f8dd60d060f15dd3a632b5adf77f471f77af2"},
}

type bornPreparation struct {
	done     chan struct{}
	cancel   context.CancelFunc
	received atomic.Int64
	err      error // published by closing done
}

func (p *bornPreparation) Write(b []byte) (int, error) {
	p.received.Add(int64(len(b)))
	return len(b), nil
}

type bornInstaller struct {
	mu     sync.Mutex
	job    *bornPreparation
	source string // optional mirror for isolated tests
	closed bool
}

func (i *bornInstaller) stopLocked() {
	if job := i.job; job != nil {
		job.cancel()
		<-job.done
		i.job = nil
	}
}
func (i *bornInstaller) close() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.closed = true
	i.stopLocked()
}

func (i *bornInstaller) startLocked(dir string) {
	if i.job != nil {
		select {
		case <-i.job.done:
		default:
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	job := &bornPreparation{done: make(chan struct{}), cancel: cancel}
	i.job = job
	base := i.source
	if base == "" {
		base = bornModelURL
	}
	go func() {
		defer close(job.done)
		defer cancel()
		job.err = installBornAssets(ctx, dir, base, bornAssets, job)
	}()
}

type assetState struct {
	State    string `json:"state"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
	Stored   int64  `json:"stored"`
	Error    string `json:"error,omitempty"`
}

func (i *bornInstaller) stateLocked(dir string) assetState {
	s := assetState{State: "idle"}
	root, err := voiceRoot(dir, false)
	if err == nil {
		defer root.Close()
	}
	for _, asset := range bornAssets {
		s.Total += asset.size
		if root != nil {
			if st, err := root.Lstat(asset.path); err == nil && st.Mode().IsRegular() {
				s.Stored += st.Size()
			}
		}
	}
	if p := i.job; p != nil {
		s.Received = min(p.received.Load(), s.Total)
		select {
		case <-p.done:
			if p.err != nil {
				s.State = "error"
				s.Error = "Voice installation failed. Check storage and connection, then retry."
				return s
			}
		default:
			s.State = "downloading"
			return s
		}
	}
	if s.Stored == s.Total && hasVoiceInstall(dir) {
		s.State = "ready"
	}
	return s
}

// All operations act on the profile-owned model, never a caller-supplied path.
// Lock order is installer then engine. Shutdown joins the sole background job.
func (a *app) bornPrepareHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !desktopauth.Verified(r) || !a.singleUser || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", 403)
		return
	}
	dir := managedBornDir()
	i := &a.bornInstaller
	i.mu.Lock()
	defer i.mu.Unlock()
	if dir == "" || i.closed {
		http.Error(w, "Voice storage unavailable", 503)
		return
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if !hasVoiceInstall(dir) {
			i.startLocked(dir)
		}
	case http.MethodDelete:
		switch r.URL.Query().Get("action") {
		case "cancel":
			i.stopLocked()
		case "remove":
			i.stopLocked()
			a.bornTTS.close()
			if err := removeBornAssets(dir, bornAssets); err != nil && !errors.Is(err, os.ErrNotExist) {
				http.Error(w, "Cannot remove managed voices. Check storage.", 409)
				return
			}
		default:
			http.Error(w, "Choose cancel or remove.", 400)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		w.WriteHeader(405)
		return
	}
	writeJSON(w, 200, i.stateLocked(dir))
}
