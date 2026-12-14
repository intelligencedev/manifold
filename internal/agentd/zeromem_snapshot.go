package agentd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"manifold/internal/agent/memory/zeromem"
)

// zeroMemSnapshotStore keeps the derived ZeroMem indexes beside the desktop
// data. Chat and Transit remain the sources of record; these files are a
// restart cache for vectors and deterministic derived structures.
type zeroMemSnapshotStore struct {
	dir string
}

func newZeroMemSnapshotStore(dir string) *zeroMemSnapshotStore {
	if dir == "" {
		return nil
	}
	return &zeroMemSnapshotStore{dir: dir}
}

func (s *zeroMemSnapshotStore) path(userID int64) string {
	return filepath.Join(s.dir, "user-"+strconv.FormatInt(userID, 10)+".json")
}

func (s *zeroMemSnapshotStore) Load(userID int64, embedder zeromem.Embedder) (zeromem.Snapshot, bool, error) {
	if s == nil {
		return zeromem.Snapshot{}, false, nil
	}
	data, err := os.ReadFile(s.path(userID))
	if errors.Is(err, os.ErrNotExist) {
		return zeromem.Snapshot{}, false, nil
	}
	if err != nil {
		return zeromem.Snapshot{}, false, err
	}
	var snapshot zeromem.Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return zeromem.Snapshot{}, false, fmt.Errorf("decode snapshot: %w", err)
	}
	if id := embedder.ID(); snapshot.Embedder != "" && snapshot.Embedder != id {
		client, ok := embedder.(*zeroMemClientEmbedder)
		if !ok || snapshot.Embedder != client.legacyID() {
			return zeromem.Snapshot{}, false, nil
		}
		// Preserve the vectors without another service call. The next save
		// replaces the legacy identity on disk.
		snapshot.Embedder = id
	}
	return snapshot, true, nil
}

func (s *zeroMemSnapshotStore) Save(userID int64, snapshot zeromem.Snapshot) error {
	if s == nil {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return fmt.Errorf("encode snapshot: %w", err)
	}
	tmp, err := os.CreateTemp(s.dir, ".zeromem-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path(userID)); err != nil {
		return err
	}
	return nil
}
