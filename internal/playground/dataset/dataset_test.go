package dataset

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/auth"
)

type memoryStore struct {
	datasets    map[string]Dataset
	rows        map[string][]Row
	snapshots   map[string]Snapshot
	snapshotErr error
}

func newMemoryStore() *memoryStore {
	return &memoryStore{datasets: map[string]Dataset{}, rows: map[string][]Row{}, snapshots: map[string]Snapshot{}}
}

func (m *memoryStore) CreateDataset(_ context.Context, ds Dataset) (Dataset, error) {
	if _, ok := m.datasets[ds.ID]; ok {
		return Dataset{}, ErrDatasetExists
	}
	m.datasets[ds.ID] = ds
	return ds, nil
}

func (m *memoryStore) UpdateDataset(_ context.Context, ds Dataset) (Dataset, error) {
	m.datasets[ds.ID] = ds
	return ds, nil
}

func (m *memoryStore) GetDataset(_ context.Context, id string) (Dataset, bool, error) {
	ds, ok := m.datasets[id]
	return ds, ok, nil
}

func (m *memoryStore) ListDatasets(context.Context) ([]Dataset, error) {
	out := []Dataset{}
	for _, ds := range m.datasets {
		out = append(out, ds)
	}
	return out, nil
}

func (m *memoryStore) CreateSnapshot(_ context.Context, snapshot Snapshot, rows []Row) (Snapshot, error) {
	if m.snapshotErr != nil {
		return Snapshot{}, m.snapshotErr
	}
	m.snapshots[snapshot.ID], m.rows[snapshot.ID] = snapshot, rows
	return snapshot, nil
}

func (m *memoryStore) ListSnapshotRows(_ context.Context, _, snapshotID string) ([]Row, error) {
	return m.rows[snapshotID], nil
}

func (m *memoryStore) DeleteDataset(_ context.Context, id string) error {
	delete(m.datasets, id)
	return nil
}

type fixedClock time.Time

func (c fixedClock) Now() time.Time { return time.Time(c) }

func TestServiceCreatesAndEditsADataset(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	store := newMemoryStore()
	service := NewService(store).WithClock(fixedClock(at))
	ctx := auth.WithUser(t.Context(), &auth.User{ID: 7})

	created, err := service.CreateDataset(ctx, Dataset{ID: "d", Name: "First", OwnerID: 99, Tags: []string{"a"}, Metadata: map[string]string{"k": "v"}}, []Row{{ID: "1"}})
	require.NoError(t, err)
	require.Equal(t, int64(7), created.OwnerID, "the signed-in user owns it, whatever the request says")
	require.Equal(t, at, created.CreatedAt)
	require.Equal(t, at, store.snapshots["d-initial"].CreatedAt)
	_, err = service.CreateDataset(ctx, Dataset{ID: "d"}, nil)
	require.ErrorIs(t, err, ErrDatasetExists)

	// Omitted tags, metadata and rows keep what is stored.
	edited, err := service.UpdateDataset(ctx, Dataset{ID: "d", Name: "Second", OwnerID: 99}, nil)
	require.NoError(t, err)
	require.Equal(t, Dataset{ID: "d", Name: "Second", OwnerID: 7, CreatedAt: at, Tags: []string{"a"}, Metadata: map[string]string{"k": "v"}}, edited)
	require.Len(t, store.rows["d-initial"], 1)
	_, err = service.UpdateDataset(ctx, Dataset{ID: "d", Name: "Second", Tags: []string{}}, []Row{{ID: "1"}, {ID: "2"}})
	require.NoError(t, err)
	got, ok, err := service.GetDataset(ctx, "d")
	require.NoError(t, err)
	require.True(t, ok)
	require.Empty(t, got.Tags)
	require.Len(t, store.rows["d-initial"], 2)

	for want, ds := range map[string]Dataset{"ID is required": {Name: "n"}, "name is required": {ID: "d", Name: " "}, "not found": {ID: "absent", Name: "n"}} {
		_, err := service.UpdateDataset(ctx, ds, nil)
		require.ErrorContains(t, err, want)
	}
	store.snapshotErr = errors.New("disk full")
	_, err = service.UpdateDataset(ctx, Dataset{ID: "d", Name: "Second"}, []Row{{ID: "3"}})
	require.ErrorIs(t, err, store.snapshotErr)
	_, err = service.CreateDataset(ctx, Dataset{ID: "e", Name: "n"}, []Row{{ID: "3"}})
	require.ErrorIs(t, err, store.snapshotErr)

	require.NoError(t, service.DeleteDataset(ctx, "d"))
	listed, err := service.ListDatasets(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, "e", listed[0].ID)
}

func TestResolveSnapshotRowsSelectsASplit(t *testing.T) {
	t.Parallel()
	store := newMemoryStore()
	store.rows["d-initial"] = []Row{{ID: "a", Split: "train"}, {ID: "b", Split: "Validation"}, {ID: "c", Split: "test"}, {ID: "d"}}
	store.rows["frozen"] = []Row{{ID: "z"}}
	service := NewService(store)
	for _, tc := range []struct {
		snapshot, slice string
		want            []string
	}{
		{"", "", []string{"a", "b", "c", "d"}},
		{"", "TRAIN", []string{"a"}},
		{"", "validation", []string{"b"}},
		{"", "eval", []string{"b", "c"}},
		{"", "custom", []string{"a", "b", "c", "d"}},
		{"frozen", "", []string{"z"}},
	} {
		rows, err := service.ResolveSnapshotRows(t.Context(), "d", tc.snapshot, tc.slice)
		require.NoError(t, err)
		var ids []string
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		require.Equal(t, tc.want, ids, "%q %q", tc.snapshot, tc.slice)
	}
}

func TestSystemClockUsesUTC(t *testing.T) {
	t.Parallel()
	now := SystemClock{}.Now()
	require.Equal(t, time.UTC, now.Location())
	require.WithinDuration(t, time.Now(), now, time.Minute)
}
