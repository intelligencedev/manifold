package judgment

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	jev "github.com/stumble/jev-go"
)

// Media is what a request shows besides its text: still pictures, or the
// pictures of one recording. All are PNG or JPEG, oldest first.
type Media struct {
	Images [][]byte
	Frames [][]byte
}

func (m Media) empty() bool { return len(m.Images) == 0 && len(m.Frames) == 0 }

type mediaEvaluator interface {
	evaluateMedia(context.Context, jev.Request, Media) (jev.Response, error)
}

// SupportsMedia reports whether endpoint can take Media. OpenAI's own service
// uses another format for pictures and takes no video.
func SupportsMedia(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && u.Host != "" && !strings.EqualFold(u.Hostname(), "api.openai.com")
}

// frameSeconds is the time step between consecutive recorded frames.
const frameSeconds = 0.5

func encodeDataURI(img []byte) string {
	mime := "image/png"
	if http.DetectContentType(img) == "image/jpeg" {
		mime = "image/jpeg"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(img)
}

func addMedia(body []byte, m Media) ([]byte, error) {
	if len(m.Images) > 0 && len(m.Frames) > 0 {
		return nil, errors.New("judgment: send pictures or a recording, not both")
	}
	add := map[string]any{}
	if len(m.Images) > 0 {
		images := make([]string, len(m.Images))
		for i, img := range m.Images {
			images[i] = encodeDataURI(img)
		}
		add["images"] = images
	} else {
		frames := make([]string, len(m.Frames))
		times := make([]float64, len(m.Frames))
		for i, img := range m.Frames {
			times[i] = float64(i) * frameSeconds
			frames[i] = encodeDataURI(img)
		}
		add["videos"] = []any{map[string]any{
			"frames": frames, "timestamps": times, "duration": float64(len(frames)) * frameSeconds,
		}}
	}
	extra, err := json.Marshal(add)
	if err != nil {
		return nil, err
	}
	body = bytes.TrimSpace(body)
	if len(body) < 3 || body[len(body)-1] != '}' {
		return nil, errors.New("judgment: request is not an object")
	}
	return append(append(body[:len(body)-1:len(body)-1], ','), extra[1:]...), nil
}
