package databases

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const FeedbackQuestionVersion = "project-feedback-v2"
const feedbackShadowSchema = `
CREATE TABLE IF NOT EXISTS feedback_shadow_jobs(
 message TEXT PRIMARY KEY REFERENCES chat_messages(id) ON DELETE CASCADE,
 prior TEXT NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE, revision TEXT NOT NULL, questions TEXT NOT NULL,
 created_ms INTEGER NOT NULL, available_ms INTEGER NOT NULL DEFAULT 0, lease TEXT NOT NULL DEFAULT '',attempts INTEGER NOT NULL DEFAULT 0,
 result TEXT CHECK(result IS NULL OR json_valid(result))
);
CREATE INDEX IF NOT EXISTS feedback_shadow_ready ON feedback_shadow_jobs(available_ms) WHERE result IS NULL;
CREATE INDEX IF NOT EXISTS feedback_shadow_prior ON feedback_shadow_jobs(prior);
CREATE TABLE IF NOT EXISTS feedback_shadow_candidates(
 message TEXT NOT NULL REFERENCES feedback_shadow_jobs(message) ON DELETE CASCADE,
 version TEXT NOT NULL, position INTEGER NOT NULL,PRIMARY KEY(message,position)
);
CREATE INDEX IF NOT EXISTS feedback_shadow_version ON feedback_shadow_candidates(version);
CREATE TRIGGER IF NOT EXISTS feedback_shadow_msg_edit AFTER UPDATE OF content,role,session_id,project_id ON chat_messages BEGIN
 DELETE FROM feedback_shadow_jobs WHERE message=OLD.id OR prior=OLD.id;
END;
CREATE TRIGGER IF NOT EXISTS feedback_shadow_forget AFTER UPDATE OF kind,value,owner,project,effective ON project_memory_events BEGIN
 DELETE FROM feedback_shadow_jobs WHERE message IN(SELECT message FROM feedback_shadow_candidates WHERE version=OLD.source);
END;
CREATE TRIGGER IF NOT EXISTS feedback_shadow_delete AFTER DELETE ON project_memory_events BEGIN
 DELETE FROM feedback_shadow_jobs WHERE message IN(SELECT message FROM feedback_shadow_candidates WHERE version=OLD.source);
END;
CREATE VIEW IF NOT EXISTS feedback_shadow_scoped_versions AS
 SELECT v.rowid AS sequence,v.source,v.owner,v.property,v.value,v.effective,v.project FROM project_memory_events v
 LEFT JOIN chat_messages m ON m.id=v.source LEFT JOIN inspector_memory_sources i ON i.source=v.source
 JOIN chat_sessions origin ON origin.id=COALESCE(m.session_id,i.session) AND origin.user_id IS v.owner
 WHERE v.kind IN ('project fact','correction') AND (m.id IS NULL OR m.project_id=v.project);
CREATE TRIGGER IF NOT EXISTS feedback_shadow_owner_change AFTER UPDATE OF user_id ON chat_sessions WHEN NEW.user_id IS NOT OLD.user_id BEGIN
 DELETE FROM feedback_shadow_jobs WHERE message IN(SELECT id FROM chat_messages WHERE session_id=OLD.id)
 OR message IN(SELECT message FROM feedback_shadow_candidates WHERE version IN(
 SELECT id FROM chat_messages WHERE session_id=OLD.id UNION ALL SELECT source FROM inspector_memory_sources WHERE session=OLD.id));
END;`

type FeedbackCandidate struct {
	Version, Property, Value string
	Effective                int64
}
type feedbackQueue struct{ store *sqliteChatStore }

func (s *sqliteChatStore) FeedbackShadowQueue() ShadowWriteQueue { return feedbackQueue{s} }
func (q feedbackQueue) EnableShadowWrites(ctx context.Context) error {
	if err := q.store.Init(ctx); err != nil {
		return err
	}
	q.store.shadowFeedback.Store(true)
	return nil
}
func (q feedbackQueue) DisableShadowWrites() { q.store.shadowFeedback.Store(false) }

// Capture only the immediately preceding assistant reply in the same project.
// Candidates come from the actual prompt receipt or an explicitly named property.
func enqueueFeedback(ctx context.Context, tx *sql.Tx, id, session, project string, at time.Time) error {
	var prior, followup, reply string
	err := tx.QueryRowContext(ctx, `SELECT p.id,u.content,p.content FROM chat_messages u JOIN chat_messages p ON p.id=(
 SELECT id FROM chat_messages WHERE session_id=u.session_id AND
 (julianday(created_at)<julianday(u.created_at) OR (julianday(created_at)=julianday(u.created_at) AND rowid<u.rowid))
 ORDER BY julianday(created_at) DESC,rowid DESC LIMIT 1)
 WHERE u.id=? AND p.role='assistant' AND p.project_id=u.project_id AND julianday(p.created_at)<=julianday(u.created_at)
 AND NOT EXISTS(SELECT 1 FROM project_memory_events WHERE source=u.id AND kind!='shadow')`, id).Scan(&prior, &followup, &reply)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT v.source,v.property,v.value,v.effective FROM feedback_shadow_scoped_versions v JOIN chat_sessions s ON s.id=?
 LEFT JOIN inspector_prompt_versions receipt ON receipt.answer=? AND receipt.version=v.source
 WHERE v.owner IS s.user_id AND v.project=? AND v.effective<=?
 AND (receipt.version IS NOT NULL OR instr(lower(?),v.property)>0 OR instr(lower(?),v.property)>0)
 ORDER BY receipt.version IS NOT NULL DESC,instr(lower(?),v.property)>0 DESC,v.effective DESC,v.sequence DESC LIMIT 5`, session, prior, project, at.UnixNano(), followup, reply, followup)
	if err != nil {
		return err
	}
	defer rows.Close()
	var candidates []FeedbackCandidate
	for rows.Next() {
		var c FeedbackCandidate
		if err := rows.Scan(&c.Version, &c.Property, &c.Value, &c.Effective); err != nil {
			return err
		}
		candidates = append(candidates, c)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}
	// With a crowded candidate set, abstain from scheduling rather than silently
	// dropping a plausible referent from the question.
	if len(candidates) > 4 {
		return nil
	}
	bytes, err := json.Marshal([]any{id, followup, prior, reply, candidates})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO feedback_shadow_jobs(message,prior,revision,questions,created_ms) VALUES(?,?,?,?,?)`, id, prior, fmt.Sprintf("%x", sha256.Sum256(bytes)), FeedbackQuestionVersion, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	for i, c := range candidates {
		if _, err = tx.ExecContext(ctx, "INSERT INTO feedback_shadow_candidates VALUES(?,?,?)", id, c.Version, i); err != nil {
			return err
		}
	}
	return nil
}
func (q feedbackQueue) ClaimShadowWrite(ctx context.Context, now time.Time, duration time.Duration) (*ShadowWriteJob, error) {
	if duration < time.Millisecond {
		return nil, errors.New("shadow lease must be at least one millisecond")
	}
	tx, err := q.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer rollbackQuietly(tx)
	j := ShadowWriteJob{Lease: uuid.NewString()}
	var ms int64
	err = tx.QueryRowContext(ctx, `UPDATE feedback_shadow_jobs SET lease=?,available_ms=?,attempts=attempts+1,questions=? WHERE message=(
 SELECT message FROM feedback_shadow_jobs WHERE result IS NULL AND questions IN (?,'project-feedback-v1') AND available_ms<=? ORDER BY available_ms,rowid LIMIT 1)
 RETURNING message,revision,attempts,created_ms`, j.Lease, now.Add(duration).UnixMilli(), FeedbackQuestionVersion, FeedbackQuestionVersion, now.UnixMilli()).Scan(&j.EntryID, &j.Revision, &j.Attempts, &ms)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.QueuedAt = time.UnixMilli(ms)
	err = tx.QueryRowContext(ctx, `SELECT u.content,p.content FROM feedback_shadow_jobs j JOIN chat_messages u ON u.id=j.message JOIN chat_messages p ON p.id=j.prior AND p.session_id=u.session_id AND p.project_id=u.project_id WHERE j.message=?`, j.EntryID).Scan(&j.Task, &j.Reply)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT v.source,v.property,v.value,v.effective FROM feedback_shadow_candidates c JOIN feedback_shadow_scoped_versions v ON v.source=c.version JOIN chat_messages u ON u.id=c.message JOIN chat_sessions s ON s.id=u.session_id WHERE c.message=? AND v.owner IS s.user_id AND v.project=u.project_id ORDER BY c.position`, j.EntryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c FeedbackCandidate
		if err = rows.Scan(&c.Version, &c.Property, &c.Value, &c.Effective); err != nil {
			return nil, err
		}
		j.Feedback = append(j.Feedback, c)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var expected int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM feedback_shadow_candidates WHERE message=?", j.EntryID).Scan(&expected); err != nil {
		return nil, err
	}
	if len(j.Feedback) != expected || expected == 0 {
		_, err = tx.ExecContext(ctx, "DELETE FROM feedback_shadow_jobs WHERE message=?", j.EntryID)
		if err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	return &j, tx.Commit()
}
func (q feedbackQueue) FinishShadowWrite(ctx context.Context, j *ShadowWriteJob, result json.RawMessage) (bool, error) {
	r, err := q.store.db.ExecContext(ctx, `UPDATE feedback_shadow_jobs SET result=?,lease='' WHERE message=? AND revision=? AND questions=? AND lease=? AND lease<>'' AND available_ms>unixepoch('subsec')*1000 AND result IS NULL`, string(result), j.EntryID, j.Revision, FeedbackQuestionVersion, j.Lease)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}
func (q feedbackQueue) RetryShadowWrite(ctx context.Context, j *ShadowWriteJob, at time.Time) error {
	_, err := q.store.db.ExecContext(ctx, "UPDATE feedback_shadow_jobs SET available_ms=?,lease='' WHERE message=? AND revision=? AND questions=? AND lease=? AND lease<>'' AND available_ms>unixepoch('subsec')*1000 AND result IS NULL", at.UnixMilli(), j.EntryID, j.Revision, FeedbackQuestionVersion, j.Lease)
	return err
}
