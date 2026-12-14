package agentd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"manifold/internal/profile"
	"net/http"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

const bornMarker = ".manifold-supertonic-3"
const bornComplete = ".ready"

func managedBornDir() string {
	dir, err := profile.Directory()
	if err != nil || !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Join(dir, "supertonic-3-3cadd1ee")
}

// Never adopt an existing model folder. Only a newly created empty directory
// or one with the app's marker may contain files owned by this installer.
func voiceRoot(dir string, create bool) (*os.Root, error) {
	if dir == "" {
		return nil, os.ErrInvalid
	}
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, os.ErrInvalid
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if err = checkVoiceRoot(root, create); err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

func checkVoiceRoot(root *os.Root, create bool) error {
	info, err := root.Lstat(bornMarker)
	if create && errors.Is(err, os.ErrNotExist) {
		files, err := os.ReadDir(root.Name())
		if err != nil || len(files) != 0 {
			return os.ErrPermission
		}
		if err = writeVoiceMarker(root, bornMarker); err != nil {
			return err
		}
	} else if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(bornModelURL)) {
		return os.ErrPermission
	} else if data, err := root.ReadFile(bornMarker); err != nil || string(data) != bornModelURL {
		return os.ErrPermission
	}
	for _, sub := range []string{"onnx", "voice_styles"} {
		st, err := root.Lstat(sub)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !st.IsDir() {
			return os.ErrPermission
		}
	}
	return nil
}

func writeVoiceMarker(root *os.Root, name string) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(bornModelURL)
	return errors.Join(err, f.Close())
}

func hasVoiceInstall(dir string) bool {
	root, err := voiceRoot(dir, false)
	if err != nil {
		return false
	}
	defer root.Close()
	info, err := root.Lstat(bornComplete)
	return err == nil && info.Mode().IsRegular() && info.Size() == int64(len(bornModelURL))
}

func verifyVoiceAsset(ctx context.Context, root *os.Root, path string, a bornAsset) error {
	st, err := root.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != a.size {
		return os.ErrInvalid
	}
	f, err := root.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 128<<10)
	for n := int64(0); n < a.size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		nr, err := io.ReadFull(f, buf[:min(int64(len(buf)), a.size-n)])
		if err != nil {
			return err
		}
		h.Write(buf[:nr])
		n += int64(nr)
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != a.digest {
		return os.ErrInvalid
	}
	return nil
}

func installBornAssets(ctx context.Context, dir, base string, assets []bornAsset, progress *bornPreparation) error {
	root, err := voiceRoot(dir, true)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Remove(bornComplete); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, a := range assets {
		if err := ctx.Err(); err != nil {
			return err
		}
		err = verifyVoiceAsset(ctx, root, a.path, a)
		if err == nil {
			progress.received.Add(a.size)
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := downloadBornAsset(ctx, root, base+a.path, a, progress); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeVoiceMarker(root, bornComplete)
}

// The public model host redirects large downloads to temporary HTTPS URLs.
// Never send credentials or surface those URLs in a diagnostic.
func downloadBornAsset(ctx context.Context, root *os.Root, url string, a bornAsset, progress io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 || req.URL.Scheme != "https" || req.URL.User != nil {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("model download returned HTTP %d", resp.StatusCode)
	}
	if err = root.MkdirAll(filepath.Dir(a.path), 0700); err != nil {
		return err
	}
	tmp := ".download-" + uuid.NewString()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = io.Copy(io.MultiWriter(f, progress), io.LimitReader(resp.Body, a.size+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = verifyVoiceAsset(ctx, root, tmp, a); err != nil {
		return err
	}
	// Exclusive publication cannot replace an unexpected destination.
	return root.Link(tmp, a.path)
}

func removeBornAssets(dir string, assets []bornAsset) error {
	root, err := voiceRoot(dir, false)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Remove(bornComplete); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, a := range assets {
		st, err := root.Lstat(a.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return os.ErrPermission
		}
		if err = root.Remove(a.path); err != nil {
			return err
		}
	}
	return nil
}

func verifyVoiceInstall(ctx context.Context, dir string) error {
	root, err := voiceRoot(dir, false)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, asset := range bornAssets {
		if err := verifyVoiceAsset(ctx, root, asset.path, asset); err != nil {
			return err
		}
	}
	return nil
}
