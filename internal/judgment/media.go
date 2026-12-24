package judgment

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	jev "github.com/stumble/jev-go"
)

// Media is what a request shows besides its text: still pictures, or the
// pictures of one recording. All are PNG, oldest first.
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

// frameSeconds is the time given to each copy of a recorded picture.
const frameSeconds = 0.5

func addMedia(body []byte, m Media) ([]byte, error) {
	if len(m.Images) > 0 && len(m.Frames) > 0 {
		return nil, errors.New("judgment: send pictures or a recording, not both")
	}
	encode := func(png []byte) string {
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}
	add := map[string]any{}
	if len(m.Images) > 0 {
		images := make([]string, len(m.Images))
		for i, png := range m.Images {
			images[i] = encode(png)
		}
		add["images"] = images
	} else {
		// Video models merge neighbouring frames in pairs. Showing every picture
		// twice keeps two different screens from being blended into one.
		var frames []string
		var times []float64
		for _, png := range m.Frames {
			for range 2 {
				times = append(times, float64(len(times))*frameSeconds)
				frames = append(frames, encode(png))
			}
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
