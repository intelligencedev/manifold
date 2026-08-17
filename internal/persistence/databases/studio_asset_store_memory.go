package databases

import (
	"context"
	"sync"
	"time"

	persist "manifold/internal/persistence"
)

// MemoryStudioAssetStore keeps asset rows in memory. It backs handler and
// service tests, and the Postgres path until that lands.
type MemoryStudioAssetStore struct {
	mu     sync.RWMutex
	assets []persist.StudioAsset
}

// NewMemoryStudioAssetStore returns an empty in-memory asset store.
func NewMemoryStudioAssetStore() *MemoryStudioAssetStore {
	return &MemoryStudioAssetStore{}
}

func (m *MemoryStudioAssetStore) Init(context.Context) error { return nil }

func (m *MemoryStudioAssetStore) ListAssets(_ context.Context, userID int64, projectID string) ([]persist.StudioAsset, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := []persist.StudioAsset{}
	for _, asset := range m.assets {
		if asset.UserID == userID && asset.ProjectID == projectID {
			out = append(out, asset)
		}
	}
	return out, nil
}

func (m *MemoryStudioAssetStore) GetAsset(_ context.Context, userID int64, projectID, assetID string) (persist.StudioAsset, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, asset := range m.assets {
		if asset.UserID == userID && asset.ProjectID == projectID && asset.ID == assetID {
			return asset, true, nil
		}
	}
	return persist.StudioAsset{}, false, nil
}

func (m *MemoryStudioAssetStore) GetAssetBySHA(_ context.Context, userID int64, projectID, sha string) (persist.StudioAsset, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, asset := range m.assets {
		if asset.UserID == userID && asset.ProjectID == projectID && asset.SHA256 == sha {
			return asset, true, nil
		}
	}
	return persist.StudioAsset{}, false, nil
}

func (m *MemoryStudioAssetStore) CreateAsset(_ context.Context, asset persist.StudioAsset) (persist.StudioAsset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if asset.CreatedAt.IsZero() {
		asset.CreatedAt = time.Now().UTC()
	}
	m.assets = append(m.assets, asset)
	return asset, nil
}

func (m *MemoryStudioAssetStore) DeleteAsset(_ context.Context, userID int64, projectID, assetID string) (persist.StudioAsset, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for i, asset := range m.assets {
		if asset.UserID == userID && asset.ProjectID == projectID && asset.ID == assetID {
			m.assets = append(m.assets[:i:i], m.assets[i+1:]...)
			return asset, true, nil
		}
	}
	return persist.StudioAsset{}, false, nil
}

func (m *MemoryStudioAssetStore) CountAssetsBySHA(_ context.Context, userID int64, projectID, sha string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	count := 0
	for _, asset := range m.assets {
		if asset.UserID == userID && asset.ProjectID == projectID && asset.SHA256 == sha {
			count++
		}
	}
	return count, nil
}
