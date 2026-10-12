package mass

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Store persists study state and lineage. The interface is deliberately small;
// SQL and file backends both implement it.
type Store interface {
	SaveStudy(ctx context.Context, study Study) error
	LoadStudy(ctx context.Context, id string) (Study, error)
	ListStudies(ctx context.Context) ([]Study, error)
	SaveRun(ctx context.Context, run RunRecord) error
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

func (s *MemoryStore) SaveRun(_ context.Context, run RunRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, existing := range s.runs[run.StudyID] {
		if existing.ID == run.ID {
			s.runs[run.StudyID][i] = run
			return nil
		}
	}
	s.runs[run.StudyID] = append(s.runs[run.StudyID], run)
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

// FileStore persists each study as one JSON bundle: simple, inspectable, and
// trivially resumable across CLI invocations.
type FileStore struct {
	Dir string
	mu  sync.Mutex
}

// NewFileStore constructs a file-backed store rooted at dir.
func NewFileStore(dir string) *FileStore { return &FileStore{Dir: dir} }

func (s *FileStore) path(id string) string {
	return filepath.Join(s.Dir, "studies", id+".json")
}

func (s *FileStore) SaveStudy(_ context.Context, study Study) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	bundle, err := s.loadLocked(study.ID)
	if err != nil {
		bundle = StudyBundle{}
	}
	bundle.Study = study
	return s.writeLocked(study.ID, bundle)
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
			continue
		}
		out = append(out, bundle.Study)
	}
	return out, nil
}

func (s *FileStore) SaveRun(_ context.Context, run RunRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	bundle, err := s.loadLocked(run.StudyID)
	if err != nil {
		bundle = StudyBundle{Study: Study{ID: run.StudyID}}
	}
	replaced := false
	for i, existing := range bundle.Runs {
		if existing.ID == run.ID {
			bundle.Runs[i] = run
			replaced = true
			break
		}
	}
	if !replaced {
		bundle.Runs = append(bundle.Runs, run)
	}
	return s.writeLocked(run.StudyID, bundle)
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

func (s *FileStore) SaveJudgment(_ context.Context, rec JudgmentRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	bundle, err := s.loadLocked(rec.StudyID)
	if err != nil {
		bundle = StudyBundle{Study: Study{ID: rec.StudyID}}
	}
	bundle.Judgments = append(bundle.Judgments, rec)
	return s.writeLocked(rec.StudyID, bundle)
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
	raw, err := os.ReadFile(s.path(id))
	if err != nil {
		return StudyBundle{}, err
	}
	var bundle StudyBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return StudyBundle{}, fmt.Errorf("mass: corrupt study bundle %q: %w", id, err)
	}
	return bundle, nil
}

func (s *FileStore) writeLocked(id string, bundle StudyBundle) error {
	if err := os.MkdirAll(filepath.Join(s.Dir, "studies"), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path(id), append(raw, '\n'), 0o644)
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
