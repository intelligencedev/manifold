package mass

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Store persists a study and its lineage. A checkpoint replaces all collected runs together.
type Store interface {
	SaveStudy(ctx context.Context, study Study) error
	LoadStudy(ctx context.Context, id string) (Study, error)
	ListStudies(ctx context.Context) ([]Study, error)
	SaveCheckpoint(ctx context.Context, study Study, runs []RunRecord) error
	ListRuns(ctx context.Context, studyID string) ([]RunRecord, error)
	SaveJudgment(ctx context.Context, rec JudgmentRecord) error
	ListJudgments(ctx context.Context, studyID string) ([]JudgmentRecord, error)
}

// MemoryStore is an in-memory Store for tests and single-process studies.
type MemoryStore struct {
	mu        sync.RWMutex
	studies   map[string]Study
	runs      map[string][]RunRecord
	judgments map[string][]JudgmentRecord
}

// NewMemoryStore constructs an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		studies:   map[string]Study{},
		runs:      map[string][]RunRecord{},
		judgments: map[string][]JudgmentRecord{},
	}
}

func (s *MemoryStore) SaveStudy(_ context.Context, study Study) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.studies[study.ID] = study
	return nil
}

func (s *MemoryStore) LoadStudy(_ context.Context, id string) (Study, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	study, ok := s.studies[id]
	if !ok {
		return Study{}, fmt.Errorf("mass: study %q not found", id)
	}
	return study, nil
}

func (s *MemoryStore) ListStudies(_ context.Context) ([]Study, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Study, 0, len(s.studies))
	for _, study := range s.studies {
		out = append(out, study)
	}
	return out, nil
}

func (s *MemoryStore) SaveCheckpoint(ctx context.Context, study Study, runs []RunRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	s.studies[study.ID] = study
	s.runs[study.ID] = append([]RunRecord(nil), runs...)
	return nil
}

func (s *MemoryStore) ListRuns(_ context.Context, studyID string) ([]RunRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]RunRecord(nil), s.runs[studyID]...), nil
}

func (s *MemoryStore) SaveJudgment(_ context.Context, rec JudgmentRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.judgments[rec.StudyID] = append(s.judgments[rec.StudyID], rec)
	return nil
}

func (s *MemoryStore) ListJudgments(_ context.Context, studyID string) ([]JudgmentRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]JudgmentRecord(nil), s.judgments[studyID]...), nil
}

// StudyBundle is the on-disk shape of one study: state plus full lineage.
type StudyBundle struct {
	Study     Study            `json:"study"`
	Runs      []RunRecord      `json:"runs"`
	Judgments []JudgmentRecord `json:"judgments"`
}

// FileStore keeps each study and its lineage together across restarts.
type FileStore struct {
	Dir string
	mu  sync.Mutex
}

// NewFileStore constructs a file-backed store rooted at dir.
func NewFileStore(dir string) *FileStore { return &FileStore{Dir: dir} }

func (s *FileStore) path(id string) string {
	return filepath.Join(s.Dir, "studies", id+".json")
}

// CreateStudy refuses to replace an existing study, including a damaged one.
func (s *FileStore) CreateStudy(ctx context.Context, study Study) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := s.loadLocked(study.ID); err == nil {
		return os.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	return s.writeLocked(study.ID, StudyBundle{Study: study})
}

func (s *FileStore) SaveStudy(ctx context.Context, study Study) error {
	return s.update(ctx, study.ID, func(b *StudyBundle) { b.Study = study })
}

func (s *FileStore) update(ctx context.Context, id string, edit func(*StudyBundle)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := s.loadLocked(id)
	if os.IsNotExist(err) {
		b.Study.ID = id
	} else if err != nil {
		return err
	}
	edit(&b)
	return s.writeLocked(id, b)
}

func (s *FileStore) LoadStudy(_ context.Context, id string) (Study, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bundle, err := s.loadLocked(id)
	if err != nil {
		return Study{}, err
	}
	return bundle.Study, nil
}

func (s *FileStore) ListStudies(_ context.Context) ([]Study, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.Dir, "studies"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Study
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		id := entry.Name()[:len(entry.Name())-len(".json")]
		bundle, err := s.loadLocked(id)
		if err != nil {
			return nil, err
		}
		out = append(out, bundle.Study)
	}
	return out, nil
}

func (s *FileStore) SaveCheckpoint(ctx context.Context, study Study, runs []RunRecord) error {
	return s.update(ctx, study.ID, func(b *StudyBundle) { b.Study = study; b.Runs = runs })
}

func (s *FileStore) ListRuns(_ context.Context, studyID string) ([]RunRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bundle, err := s.loadLocked(studyID)
	if err != nil {
		return nil, err
	}
	return bundle.Runs, nil
}

func (s *FileStore) SaveJudgment(ctx context.Context, rec JudgmentRecord) error {
	return s.update(ctx, rec.StudyID, func(b *StudyBundle) { b.Judgments = append(b.Judgments, rec) })
}

func (s *FileStore) ListJudgments(_ context.Context, studyID string) ([]JudgmentRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bundle, err := s.loadLocked(studyID)
	if err != nil {
		return nil, err
	}
	return bundle.Judgments, nil
}

func (s *FileStore) loadLocked(id string) (StudyBundle, error) {
	if !filepath.IsLocal(id) || id == "." || strings.ContainsAny(id, `/\:`) || strings.HasSuffix(id, ".") || strings.TrimSpace(id) != id {
		return StudyBundle{}, fmt.Errorf("mass: invalid study identifier")
	}
	info, err := os.Lstat(s.path(id))
	if err != nil {
		return StudyBundle{}, err
	}
	if !info.Mode().IsRegular() {
		return StudyBundle{}, fmt.Errorf("mass: expected a regular study file")
	}
	raw, err := os.ReadFile(s.path(id))
	if err != nil {
		return StudyBundle{}, err
	}
	var bundle StudyBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return StudyBundle{}, fmt.Errorf("mass: corrupt study bundle %q: %w", id, err)
	}
	if bundle.Study.ID != id {
		return StudyBundle{}, fmt.Errorf("mass: mismatched study identifier")
	}
	return bundle, nil
}

func (s *FileStore) writeLocked(id string, bundle StudyBundle) error {
	if err := os.MkdirAll(filepath.Join(s.Dir, "studies"), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return err
	}
	return writePrivateJSON(s.path(id), raw)
}

func writePrivateJSON(path string, raw []byte) error {
	return replaceFile(path, func(file *os.File) error {
		_, err := file.Write(append(raw, '\n'))
		return err
	})
}

// Keep the last readable file until its complete replacement is on disk.
func replaceFile(path string, encode func(*os.File) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".mass-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = encode(f)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// StoreAudit adapts a Store to the AuditSink seam.
type StoreAudit struct {
	Store Store
}

// RecordJudgment persists one audit judgment.
func (a StoreAudit) RecordJudgment(rec JudgmentRecord) {
	if a.Store == nil {
		return
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	_ = a.Store.SaveJudgment(context.Background(), rec)
}

// SchemaDDL is the reference SQL for the mass_* tables used by the SQL-backed
// Store (SQLite/Postgres parity, same pattern as internal/durable).
const SchemaDDL = `
CREATE TABLE IF NOT EXISTS mass_studies (
  id            TEXT PRIMARY KEY,
  task_id       TEXT NOT NULL,
  generation    INTEGER NOT NULL DEFAULT 0,
  iteration     INTEGER NOT NULL DEFAULT 0,
  champion_hash TEXT,
  state         JSONB NOT NULL,
  regression    INTEGER NOT NULL DEFAULT 0,
  created_at    TIMESTAMP NOT NULL,
  updated_at    TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS mass_workflows (
  hash      TEXT PRIMARY KEY,
  study_id  TEXT NOT NULL,
  version   INTEGER NOT NULL,
  spec      JSONB NOT NULL,
  created_at TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS mass_runs (
  id            TEXT PRIMARY KEY,
  study_id      TEXT NOT NULL,
  workflow_hash TEXT NOT NULL,
  seed          BIGINT NOT NULL,
  workspace     JSONB NOT NULL,
  trajectory    JSONB NOT NULL,
  tokens        INTEGER NOT NULL DEFAULT 0,
  score         DOUBLE PRECISION NOT NULL DEFAULT 0,
  rank          INTEGER NOT NULL DEFAULT 0,
  created_at    TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS mass_judgments (
  id          TEXT PRIMARY KEY,
  study_id    TEXT NOT NULL,
  kind        TEXT NOT NULL,
  left_run_id TEXT,
  right_run_id TEXT,
  preference  JSONB NOT NULL,
  judge       TEXT NOT NULL,
  created_at  TIMESTAMP NOT NULL
);

CREATE TABLE IF NOT EXISTS mass_rankings (
  study_id  TEXT NOT NULL,
  run_id    TEXT NOT NULL,
  score     DOUBLE PRECISION NOT NULL,
  rank      INTEGER NOT NULL,
  PRIMARY KEY (study_id, run_id)
);

CREATE TABLE IF NOT EXISTS mass_exports (
  id          TEXT PRIMARY KEY,
  study_id    TEXT NOT NULL,
  manifest    JSONB NOT NULL,
  created_at  TIMESTAMP NOT NULL
);
`
