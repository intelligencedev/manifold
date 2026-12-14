package databases

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"manifold/internal/agent/memory"

	"github.com/google/uuid"
)

const ShadowQuestionVersion = "evolving-v1"

// The queue contains pointers and advisory answers. No memory retrieval query
// joins it. Completion updates the claimed row instead of inserting a second result.
type ShadowWriteJob struct {
	Feedback                             []FeedbackCandidate
	QueuedAt                             time.Time
	EntryID, Revision, Lease             string
	Task, Reply, Summary, Outcome        string
	PassedChecks, FailedChecks, Attempts int
}

type ShadowWriteQueue interface {
	EnableShadowWrites(context.Context) error
	DisableShadowWrites()
	ClaimShadowWrite(context.Context, time.Time, time.Duration) (*ShadowWriteJob, error)
	FinishShadowWrite(context.Context, *ShadowWriteJob, json.RawMessage) (bool, error)
	RetryShadowWrite(context.Context, *ShadowWriteJob, time.Time) error
}

func (s *sqliteEvolvingMemoryStore) EnableShadowWrites(ctx context.Context) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuietly(tx)
	_, err = tx.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS memory_shadow_jobs (
 entry_id TEXT NOT NULL REFERENCES evolving_memories(id) ON DELETE CASCADE,
 revision TEXT NOT NULL, question_version TEXT NOT NULL, assistant_id TEXT NOT NULL, user_message_id TEXT NOT NULL,
 available_ms INTEGER NOT NULL DEFAULT 0, lease TEXT NOT NULL DEFAULT '', attempts INTEGER NOT NULL DEFAULT 0,
 result TEXT CHECK(result IS NULL OR json_valid(result)), PRIMARY KEY(entry_id,revision,question_version)
);
CREATE INDEX IF NOT EXISTS memory_shadow_ready ON memory_shadow_jobs(available_ms) WHERE result IS NULL;
CREATE INDEX IF NOT EXISTS memory_shadow_assistant ON memory_shadow_jobs(assistant_id);
CREATE INDEX IF NOT EXISTS memory_shadow_user_message ON memory_shadow_jobs(user_message_id);
CREATE TRIGGER IF NOT EXISTS memory_shadow_episode_deleted AFTER DELETE ON evolving_memories
BEGIN DELETE FROM memory_shadow_jobs WHERE entry_id=OLD.id; END;
CREATE TRIGGER IF NOT EXISTS memory_shadow_episode_changed AFTER UPDATE OF input,output,summary,structured_feedback,project_id ON evolving_memories
WHEN OLD.input IS NOT NEW.input OR OLD.output IS NOT NEW.output OR OLD.summary IS NOT NEW.summary OR OLD.structured_feedback IS NOT NEW.structured_feedback OR OLD.project_id IS NOT NEW.project_id
BEGIN DELETE FROM memory_shadow_jobs WHERE entry_id=OLD.id; END;
CREATE TRIGGER IF NOT EXISTS memory_shadow_message_deleted AFTER DELETE ON chat_messages
BEGIN DELETE FROM memory_shadow_jobs WHERE assistant_id=OLD.id OR user_message_id=OLD.id; END;
CREATE TRIGGER IF NOT EXISTS memory_shadow_message_changed AFTER UPDATE OF content,session_id,role,project_id ON chat_messages
WHEN OLD.content IS NOT NEW.content OR OLD.session_id IS NOT NEW.session_id OR OLD.role IS NOT NEW.role OR OLD.project_id IS NOT NEW.project_id
BEGIN DELETE FROM memory_shadow_jobs WHERE assistant_id=OLD.id OR user_message_id=OLD.id; END;
CREATE VIEW IF NOT EXISTS memory_shadow_sources AS
SELECT j.rowid AS job_id,u.content AS task,a.content AS reply,e.summary,e.structured_feedback
FROM memory_shadow_jobs j JOIN evolving_memories e ON e.id=j.entry_id
JOIN chat_sessions s ON s.id=e.session_id AND COALESCE(s.user_id,0)=e.user_id
JOIN chat_messages a ON a.id=j.assistant_id AND a.session_id=s.id AND a.project_id=e.project_id AND a.role='assistant'
JOIN chat_messages u ON u.id=j.user_message_id AND u.session_id=s.id AND u.project_id=e.project_id AND u.role='user'
WHERE e.expires_at IS NULL OR julianday(e.expires_at)>julianday('now');`)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		s.shadowWrites.Store(true)
	}
	return err
}

func (s *sqliteEvolvingMemoryStore) DisableShadowWrites() { s.shadowWrites.Store(false) }

func enqueueShadowWrite(ctx context.Context, tx *sql.Tx, r storedMemoryEntry, userID int64, sessionID string) error {
	var f memory.StructuredFeedback
	if len(r.StructuredFeedback) == 0 || json.Unmarshal(r.StructuredFeedback, &f) != nil || f.AssessmentVersion != 1 || f.Source.AssistantID == "" || f.Source.UserMessageID == "" || f.Source.RunID == "" {
		return nil
	}
	data, err := json.Marshal([]string{r.Input, r.Output, r.Summary, string(r.StructuredFeedback)})
	if err != nil {
		return err
	}
	revision := fmt.Sprintf("%x", sha256.Sum256(data))
	_, err = tx.ExecContext(ctx, `INSERT INTO memory_shadow_jobs(entry_id,revision,question_version,assistant_id,user_message_id)
SELECT ?,?,?,?,? FROM chat_sessions WHERE id=? AND COALESCE(user_id,0)=? ON CONFLICT(entry_id,revision,question_version) DO NOTHING`, r.ID.String(), revision, ShadowQuestionVersion, f.Source.AssistantID, f.Source.UserMessageID, sessionID, userID)
	return err
}

func (s *sqliteEvolvingMemoryStore) ClaimShadowWrite(ctx context.Context, now time.Time, leaseDuration time.Duration) (*ShadowWriteJob, error) {
	if leaseDuration < time.Millisecond {
		return nil, errors.New("shadow lease must be at least one millisecond")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer rollbackQuietly(tx)
	job := ShadowWriteJob{Lease: uuid.NewString()}
	var id int64
	err = tx.QueryRowContext(ctx, `UPDATE memory_shadow_jobs SET lease=?,available_ms=?,attempts=attempts+1 WHERE rowid=(
SELECT j.rowid FROM memory_shadow_jobs j WHERE j.result IS NULL AND j.question_version=? AND j.available_ms<=?
AND EXISTS(SELECT 1 FROM memory_shadow_sources v WHERE v.job_id=j.rowid)
ORDER BY j.available_ms,j.rowid LIMIT 1) RETURNING rowid,entry_id,revision,attempts`, job.Lease, now.Add(leaseDuration).UnixMilli(), ShadowQuestionVersion, now.UnixMilli()).Scan(&id, &job.EntryID, &job.Revision, &job.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT task,reply,summary,structured_feedback FROM memory_shadow_sources WHERE job_id=?`, id).Scan(&job.Task, &job.Reply, &job.Summary, &raw)
	if err != nil {
		return nil, err
	}
	var feedback memory.StructuredFeedback
	if err = json.Unmarshal([]byte(raw), &feedback); err != nil {
		return nil, err
	}
	job.Outcome = string(feedback.Type)
	for _, c := range feedback.Checks {
		if c.Passed {
			job.PassedChecks++
		} else {
			job.FailedChecks++
		}
	}
	return &job, tx.Commit()
}

func (s *sqliteEvolvingMemoryStore) FinishShadowWrite(ctx context.Context, job *ShadowWriteJob, result json.RawMessage) (bool, error) {
	r, err := s.db.ExecContext(ctx, `UPDATE memory_shadow_jobs SET result=?,lease='' WHERE entry_id=? AND revision=? AND question_version=? AND lease=? AND lease<>'' AND available_ms>unixepoch('subsec')*1000 AND result IS NULL
AND EXISTS(SELECT 1 FROM memory_shadow_sources v WHERE v.job_id=memory_shadow_jobs.rowid)`, string(result), job.EntryID, job.Revision, ShadowQuestionVersion, job.Lease)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}

func (s *sqliteEvolvingMemoryStore) RetryShadowWrite(ctx context.Context, job *ShadowWriteJob, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE memory_shadow_jobs SET lease='',available_ms=? WHERE entry_id=? AND revision=? AND question_version=? AND lease=? AND lease<>'' AND available_ms>unixepoch('subsec')*1000 AND result IS NULL`, at.UnixMilli(), job.EntryID, job.Revision, ShadowQuestionVersion, job.Lease)
	return err
}
