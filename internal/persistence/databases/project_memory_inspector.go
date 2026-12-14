package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"manifold/internal/persistence"

	"github.com/google/uuid"
)

type InspectorVersion struct {
	ID, Property, Value, Session, Origin, Supersedes, Feedback string
	Effective                                                  time.Time
	Current                                                    bool
}
type InspectorUse struct{ Version, Property, Excerpt, Reason string }
type InspectorAnswer struct {
	ID, Project, Preview string
	Versions             []InspectorUse
}
type ProjectInspection struct {
	ShadowFeedback []json.RawMessage
	Project        string
	Versions       []InspectorVersion
	Answers        []InspectorAnswer
}

var ErrVersionChanged = errors.New("this version is no longer current")
var ErrInspectorInput = errors.New("invalid memory action or value")

func inspectorProject(ctx context.Context, tx *sql.Tx, owner *int64, session string) (string, error) {
	var project string
	err := tx.QueryRowContext(ctx, "SELECT project_id FROM chat_sessions WHERE id=? AND user_id IS ?", session, owner).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		err = persistence.ErrNotFound
	}
	return project, err
}

func (s *sqliteChatStore) InspectProjectMemory(ctx context.Context, owner *int64, session string) (ProjectInspection, error) {
	var out ProjectInspection
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer rollbackQuietly(tx)
	out.Project, err = inspectorProject(ctx, tx, owner, session)
	if err != nil {
		return out, err
	}
	now := time.Now().UnixNano()
	rows, err := tx.QueryContext(ctx, `SELECT v.source,v.property,v.value,COALESCE(m.session_id,i.session),CASE WHEN i.source IS NULL THEN 'Chat' ELSE 'Inspector' END,v.target,v.effective,
 v.source=(SELECT source FROM project_memory_events WHERE owner IS v.owner AND project=v.project AND property=v.property AND kind IN ('project fact','correction') AND effective<=? ORDER BY effective DESC,rowid DESC LIMIT 1),
 COALESCE((SELECT kind FROM project_memory_events WHERE target=v.source AND kind IN ('confirm','dispute') AND effective<=? ORDER BY effective DESC,rowid DESC LIMIT 1),'')
 FROM project_memory_events v LEFT JOIN chat_messages m ON m.id=v.source LEFT JOIN inspector_memory_sources i ON i.source=v.source
 WHERE v.owner IS ? AND v.project=? AND v.kind IN ('project fact','correction') ORDER BY v.property,v.effective DESC,v.rowid DESC`, now, now, owner, out.Project)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var v InspectorVersion
		var ts int64
		if err := rows.Scan(&v.ID, &v.Property, &v.Value, &v.Session, &v.Origin, &v.Supersedes, &ts, &v.Current, &v.Feedback); err != nil {
			return out, err
		}
		v.Effective = time.Unix(0, ts).UTC()
		out.Versions = append(out.Versions, v)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	uses, err := tx.QueryContext(ctx, `WITH recent AS (SELECT m.id,m.project_id,substr(m.content,1,100) AS preview,m.rowid AS seq FROM chat_messages m
 WHERE m.session_id=? AND EXISTS (SELECT 1 FROM inspector_prompt_versions p WHERE p.answer=m.id) ORDER BY m.rowid DESC LIMIT 50)
 SELECT r.id,r.project_id,r.preview,p.version,p.reason,COALESCE(v.property,''),p.excerpt
 FROM recent r JOIN inspector_prompt_versions p ON p.answer=r.id LEFT JOIN project_memory_events v ON v.source=p.version AND v.owner IS ? AND v.project=r.project_id AND v.kind IN ('project fact','correction') ORDER BY r.seq DESC,p.version`, session, owner)
	if err != nil {
		return out, err
	}
	defer uses.Close()
	for uses.Next() {
		var a InspectorAnswer
		var u InspectorUse
		if err := uses.Scan(&a.ID, &a.Project, &a.Preview, &u.Version, &u.Reason, &u.Property, &u.Excerpt); err != nil {
			return out, err
		}
		if len(out.Answers) == 0 || out.Answers[len(out.Answers)-1].ID != a.ID {
			out.Answers = append(out.Answers, a)
		}
		if u.Version != "" {
			last := &out.Answers[len(out.Answers)-1]
			last.Versions = append(last.Versions, u)
		}
	}
	if err = uses.Err(); err != nil {
		return out, err
	}
	judgments, err := tx.QueryContext(ctx, `SELECT result FROM feedback_shadow_jobs j JOIN chat_messages u ON u.id=j.message WHERE u.session_id=? AND u.project_id=? AND result IS NOT NULL ORDER BY j.rowid DESC LIMIT 50`, session, out.Project)
	if err != nil {
		return out, err
	}
	defer judgments.Close()
	for judgments.Next() {
		var raw string
		if err := judgments.Scan(&raw); err != nil {
			return out, err
		}
		out.ShadowFeedback = append(out.ShadowFeedback, json.RawMessage(raw))
	}
	return out, judgments.Err()
}

func (s *sqliteChatStore) ChangeProjectMemory(ctx context.Context, owner *int64, session, expectedProject, id, action, value string) error {
	value = strings.TrimSpace(value)
	if action != "correct" && action != "dispute" && action != "forget" || action == "correct" && (value == "" || len(value) > 200 || strings.IndexFunc(value, unicode.IsControl) >= 0) {
		return ErrInspectorInput
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuietly(tx)
	project, err := inspectorProject(ctx, tx, owner, session)
	if err != nil {
		return err
	}
	if project == "" || project != expectedProject {
		return ErrVersionChanged
	}
	var key, old string
	err = tx.QueryRowContext(ctx, `SELECT property,value FROM project_memory_events WHERE source=? AND owner IS ? AND project=? AND kind IN ('project fact','correction')`, id, owner, project).Scan(&key, &old)
	if errors.Is(err, sql.ErrNoRows) {
		return persistence.ErrNotFound
	}
	if err != nil {
		return err
	}
	if action == "forget" {
		// Keep an empty marker so Zero-Mem cannot re-index the original message as raw evidence.
		_, err = tx.ExecContext(ctx, `UPDATE project_memory_events SET kind='forgotten',value='' WHERE source=? OR (target=? AND kind IN ('dispute','confirm'))`, id, id)
	} else {
		now := time.Now().UnixNano()
		var current string
		err = tx.QueryRowContext(ctx, `SELECT source FROM project_memory_events WHERE owner IS ? AND project=? AND property=? AND effective<=? AND kind IN ('project fact','correction') ORDER BY effective DESC,rowid DESC LIMIT 1`, owner, project, key, now).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrVersionChanged
		}
		if err != nil {
			return err
		}
		if current != id {
			return ErrVersionChanged
		}
		source := uuid.NewString()
		if _, err = tx.ExecContext(ctx, "INSERT INTO inspector_memory_sources VALUES(?,?)", source, session); err != nil {
			return err
		}
		kind := "correction"
		if action == "dispute" {
			kind = "dispute"
			value = old
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO project_memory_events(source,owner,project,property,value,kind,target,effective) VALUES(?,?,?,?,?,?,?,?)`, source, owner, project, key, value, kind, id, now)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
