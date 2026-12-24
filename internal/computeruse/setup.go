package computeruse

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// SetupFileName is the profile file that remembers how far setup got.
const SetupFileName = "computer-use-setup.json"

// Setup remembers which permissions were requested and whether this copy of
// the app once received a picture of the screen. It holds no picture.
type Setup struct {
	path string
	app  string
}

type setupRecord struct {
	Asked []string `json:"asked,omitempty"`
	// PictureApp is the app the system took the picture for. The system keeps
	// its consent by location, so a moved app has to be tested again.
	PictureApp string    `json:"pictureApp,omitempty"`
	PictureAt  time.Time `json:"pictureAt,omitzero"`
}

// The settings window and a running task use the same file.
var setupMu sync.Mutex

// NewSetup reads and writes the setup record in the profile directory dir.
func NewSetup(dir string) *Setup {
	app, _ := os.Executable()
	return &Setup{path: filepath.Join(dir, SetupFileName), app: app}
}

// Asked lists the permissions that were requested before.
func (s *Setup) Asked() []string {
	setupMu.Lock()
	defer setupMu.Unlock()
	return s.load().Asked
}

// Picture reports whether this copy of the app received a test picture.
func (s *Setup) Picture() bool {
	setupMu.Lock()
	defer setupMu.Unlock()
	return s.app != "" && s.load().PictureApp == s.app
}

// MarkAsked records that a permission was requested.
func (s *Setup) MarkAsked(kind string) error {
	return s.change(func(r *setupRecord) {
		if !slices.Contains(r.Asked, kind) {
			r.Asked = append(r.Asked, kind)
		}
	})
}

// MarkPicture records that the driver returned a picture.
func (s *Setup) MarkPicture() error {
	return s.change(func(r *setupRecord) { r.PictureApp, r.PictureAt = s.app, time.Now().UTC() })
}

// DropPicture forgets the test picture, because the system asked again and
// was not told yes.
func (s *Setup) DropPicture() error {
	if !s.Picture() {
		return nil
	}
	return s.change(func(r *setupRecord) { r.PictureApp, r.PictureAt = "", time.Time{} })
}

// load treats an unreadable record as a setup that was never done.
func (s *Setup) load() setupRecord {
	var r setupRecord
	data, err := os.ReadFile(s.path)
	if err != nil || json.Unmarshal(data, &r) != nil {
		return setupRecord{}
	}
	return r
}

func (s *Setup) change(edit func(*setupRecord)) error {
	setupMu.Lock()
	defer setupMu.Unlock()
	r := s.load()
	edit(&r)
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".computer-use-setup-*.tmp")
	if err != nil {
		return fmt.Errorf("save computer-use setup: %w", err)
	}
	defer os.Remove(tmp.Name())
	// CreateTemp gives the file mode 0600.
	_, err = tmp.Write(append(data, '\n'))
	if err = errors.Join(err, tmp.Close()); err != nil {
		return fmt.Errorf("save computer-use setup: %w", err)
	}
	return os.Rename(tmp.Name(), s.path)
}
