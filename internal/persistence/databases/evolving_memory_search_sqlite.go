package databases

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"manifold/internal/agent/memory"

	"github.com/google/uuid"
)

// Search reads memories from every chat, so it runs in two steps: score using
// only the columns the score needs, then load full rows for the winners.
// Neither query sorts in SQL, which would copy whole rows to a temporary file.

// initEmbeddingBlobs keeps a binary copy of each embedding, which decodes far
// faster than the JSON column. The JSON column remains the source of truth.
func (s *sqliteEvolvingMemoryStore) initEmbeddingBlobs(ctx context.Context) error {
	if err := ensureSQLiteColumn(ctx, s.db, "evolving_memories", "embedding_bin", "BLOB"); err != nil {
		return err
	}
	// A build without the binary column can rewrite only the JSON.
	if _, err := s.db.ExecContext(ctx, `
CREATE TRIGGER IF NOT EXISTS evolving_memories_embedding_stale AFTER UPDATE OF embedding ON evolving_memories
WHEN NEW.embedding IS NOT OLD.embedding AND NEW.embedding_bin IS OLD.embedding_bin
BEGIN UPDATE evolving_memories SET embedding_bin=NULL WHERE id=NEW.id; END`); err != nil {
		return err
	}
	after := ""
	for {
		next, err := s.backfillEmbeddingBlobs(ctx, after)
		if err != nil || next == "" {
			return err
		}
		after = next
	}
}

// backfillEmbeddingBlobs converts one batch of rows after the given ID and
// returns the last ID it handled, or "" when none remain.
func (s *sqliteEvolvingMemoryStore) backfillEmbeddingBlobs(ctx context.Context, after string) (string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, embedding FROM evolving_memories WHERE id > ? AND embedding_bin IS NULL ORDER BY id LIMIT 500`, after)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	var blobs [][]byte
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return "", err
		}
		ids, blobs = append(ids, id), append(blobs, embeddingBlob([]byte(raw)))
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return "", err
	}
	if err := rows.Close(); err != nil {
		return "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer rollbackQuietly(tx)
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE evolving_memories SET embedding_bin=? WHERE id=?`, blobs[i], id); err != nil {
			return "", err
		}
	}
	return ids[len(ids)-1], tx.Commit()
}

// embeddingBlob converts stored embedding JSON. It returns nil, so search falls
// back to the JSON, when there is no readable vector.
func embeddingBlob(raw []byte) []byte {
	var values []float32
	if json.Unmarshal(raw, &values) != nil || len(values) == 0 {
		return nil
	}
	return float32Blob(values)
}

func decodeEmbedding(blob []byte, raw sql.NullString) ([]float32, error) {
	if len(blob) > 0 {
		values := make([]float32, len(blob)/4)
		for i := range values {
			values[i] = math.Float32frombits(binary.LittleEndian.Uint32(blob[i*4:]))
		}
		return values, nil
	}
	var values []float32
	if raw.Valid {
		if err := json.Unmarshal([]byte(raw.String), &values); err != nil {
			return nil, fmt.Errorf("unmarshal embedding: %w", err)
		}
	}
	return values, nil
}

type memoryHit struct {
	id      string
	score   float64
	created time.Time
}

// searchRows returns what a search may see. Lessons are shared across all of the
// user's chats. Verified project checks stay bound to their project, and reach
// other chats only when project reuse is enabled.
func (s *sqliteEvolvingMemoryStore) searchRows(ctx context.Context, userID int64, sessionID, columns string) (*sql.Rows, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	return s.db.QueryContext(ctx, `SELECT `+columns+` FROM evolving_memories
WHERE user_id = ?
	AND ((scope<>'project' AND NOT (scope='user' AND memory_type='procedural'))
		OR (scope='project' AND project_id<>'' AND project_id=? AND (session_id=? OR ?)))
	AND (expires_at IS NULL OR expires_at > ?)`,
		userID, memory.MemoryProject(ctx), normalizeMemorySessionID(sessionID), memory.ProjectReuseEnabled(ctx), time.Now().UTC())
}

// loadHits loads the k best hits in rank order. Ties go to the newer memory.
func (s *sqliteEvolvingMemoryStore) loadHits(ctx context.Context, hits []memoryHit, k int) ([]memory.ScoredMemoryEntry, error) {
	if k <= 0 {
		k = 4
	}
	slices.SortFunc(hits, func(a, b memoryHit) int {
		return cmp.Or(cmp.Compare(b.score, a.score), b.created.Compare(a.created), strings.Compare(a.id, b.id))
	})
	hits = hits[:min(k, len(hits))]
	if len(hits) == 0 {
		return nil, nil
	}
	ids := make([]string, len(hits))
	for i, hit := range hits {
		ids[i] = hit.id
	}
	inSQL, args := sqliteStringInClause(ids)
	rows, err := s.db.QueryContext(ctx, sqliteEvolvingSelectSQL+`WHERE id IN (`+inSQL+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	entries, err := scanSQLiteEvolvingRows(rows)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*memory.MemoryEntry, len(entries))
	for _, entry := range entries {
		byID[entry.ID] = entry
	}
	out := make([]memory.ScoredMemoryEntry, 0, len(hits))
	for _, hit := range hits {
		if entry := byID[hit.id]; entry != nil {
			out = append(out, memory.ScoredMemoryEntry{Entry: entry, Score: hit.score})
		}
	}
	return out, nil
}

func (s *sqliteEvolvingMemoryStore) SearchTopK(ctx context.Context, userID int64, sessionID string, queryVec []float32, k int) ([]memory.ScoredMemoryEntry, error) {
	if len(queryVec) == 0 {
		return nil, nil
	}
	rows, err := s.searchRows(ctx, userID, sessionID, `id, created_at, embedding_bin, CASE WHEN embedding_bin IS NULL THEN embedding END`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var hits []memoryHit
	for rows.Next() {
		var hit memoryHit
		var blob []byte
		var raw sql.NullString
		if err := rows.Scan(&hit.id, &hit.created, &blob, &raw); err != nil {
			return nil, err
		}
		embedding, err := decodeEmbedding(blob, raw)
		if err != nil {
			return nil, err
		}
		if len(embedding) == 0 {
			continue
		}
		hit.score = cosineMemoryVectors(queryVec, embedding)
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return s.loadHits(ctx, hits, k)
}

func (s *sqliteEvolvingMemoryStore) KeywordSearch(ctx context.Context, userID int64, sessionID string, query string, k int) ([]memory.ScoredMemoryEntry, error) {
	terms := memory.KeywordQueryTerms(strings.TrimSpace(query))
	if len(terms) == 0 {
		return nil, nil
	}
	rows, err := s.searchRows(ctx, userID, sessionID, `id, created_at, input, summary, strategy_card`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var hits []memoryHit
	for rows.Next() {
		var hit memoryHit
		var input, summary, strategy string
		if err := rows.Scan(&hit.id, &hit.created, &input, &summary, &strategy); err != nil {
			return nil, err
		}
		textTerms := memory.KeywordQueryTerms(strings.Join([]string{input, summary, strategy}, " "))
		matches := 0
		for term := range terms {
			if _, ok := textTerms[term]; ok {
				matches++
			}
		}
		hit.score = float64(matches) / float64(len(terms))
		if matches > 0 && memory.KeywordMatchAdmitted(matches, hit.score) {
			hits = append(hits, hit)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return s.loadHits(ctx, hits, k)
}

// FindForUser returns the user's entries among ids, whichever chat owns them.
func (s *sqliteEvolvingMemoryStore) FindForUser(ctx context.Context, userID int64, ids []string) ([]memory.StoredMemory, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	// Edits can name IDs that never existed, so skip malformed ones.
	var valid []string
	for _, id := range ids {
		if parsed, err := uuid.Parse(strings.TrimSpace(id)); err == nil {
			valid = append(valid, parsed.String())
		}
	}
	if len(valid) == 0 {
		return nil, nil
	}
	inSQL, args := sqliteStringInClause(valid)
	args = append([]any{userID}, args...)
	rows, err := s.db.QueryContext(ctx, `SELECT id, session_id FROM evolving_memories WHERE user_id = ? AND id IN (`+inSQL+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	sessions := map[string]string{}
	for rows.Next() {
		var id, session string
		if err := rows.Scan(&id, &session); err != nil {
			return nil, err
		}
		sessions[id] = session
	}
	if err := rows.Err(); err != nil || len(sessions) == 0 {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	full, err := s.db.QueryContext(ctx, sqliteEvolvingSelectSQL+`WHERE user_id = ? AND id IN (`+inSQL+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = full.Close() }()
	entries, err := scanSQLiteEvolvingRows(full)
	if err != nil {
		return nil, err
	}
	out := make([]memory.StoredMemory, 0, len(entries))
	for _, entry := range entries {
		out = append(out, memory.StoredMemory{SessionID: sessions[entry.ID], Entry: entry})
	}
	return out, nil
}

// PurgeArchived removes archived copies, so a deleted memory is not retained.
func (s *sqliteEvolvingMemoryStore) PurgeArchived(ctx context.Context, userID int64, ids []string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	inSQL, args := sqliteStringInClause(ids)
	args = append([]any{userID}, args...)
	_, err := s.db.ExecContext(ctx, `DELETE FROM evolving_memory_archive WHERE user_id = ? AND original_id IN (`+inSQL+`)`, args...)
	return err
}
