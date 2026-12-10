package databases

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"manifold/internal/persistence"
)

// Source rows own all derived data. In particular, deleting a correction restores
// the preceding live version, and deleting a claim removes feedback about it.
const projectMemorySchema = `
CREATE TABLE IF NOT EXISTS inspector_memory_sources (
 source TEXT PRIMARY KEY, session TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE
);
CREATE TRIGGER IF NOT EXISTS inspector_memory_source_delete AFTER DELETE ON inspector_memory_sources BEGIN
 DELETE FROM project_memory_events WHERE source=OLD.source;
 UPDATE project_memory_events SET kind='shadow',target='',value='' WHERE target=OLD.source AND kind IN ('confirm','dispute');
END;
CREATE TABLE IF NOT EXISTS inspector_prompt_versions (
 answer TEXT NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE, version TEXT NOT NULL, reason TEXT NOT NULL, excerpt TEXT NOT NULL,
 PRIMARY KEY(answer,version)
);
CREATE TABLE IF NOT EXISTS project_memory_events (
 source TEXT PRIMARY KEY, owner INTEGER, project TEXT NOT NULL, property TEXT NOT NULL,
 value TEXT NOT NULL, kind TEXT NOT NULL, target TEXT NOT NULL, effective INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS inspector_version_usage ON inspector_prompt_versions(version) WHERE version<>'';
CREATE TRIGGER IF NOT EXISTS inspector_scrub_deleted AFTER DELETE ON project_memory_events BEGIN
 UPDATE inspector_prompt_versions SET excerpt='' WHERE version=OLD.source;
END;
CREATE TRIGGER IF NOT EXISTS inspector_scrub_forgotten AFTER UPDATE OF kind ON project_memory_events WHEN NEW.kind='forgotten' BEGIN
 UPDATE inspector_prompt_versions SET excerpt='' WHERE version=OLD.source;
END;
CREATE INDEX IF NOT EXISTS project_memory_lookup ON project_memory_events(owner,project,property,effective DESC);
CREATE INDEX IF NOT EXISTS project_memory_feedback ON project_memory_events(target,effective DESC) WHERE kind IN ('confirm','dispute');
CREATE TRIGGER IF NOT EXISTS project_memory_reply AFTER INSERT ON chat_messages WHEN NEW.role!='user' BEGIN
 INSERT INTO project_memory_events(source,owner,project,property,value,kind,target,effective)
 SELECT NEW.id,e.owner,e.project,'','','context',e.source,e.effective FROM project_memory_events e
 WHERE e.project=NEW.project_id AND e.source=(SELECT m.id FROM chat_messages m WHERE m.session_id=NEW.session_id
 AND lower(trim(m.role))='user' AND julianday(m.created_at)<=julianday(NEW.created_at)
 ORDER BY julianday(m.created_at) DESC,m.rowid DESC LIMIT 1);
END;
CREATE TRIGGER IF NOT EXISTS project_memory_delete AFTER DELETE ON chat_messages BEGIN
 DELETE FROM project_memory_events WHERE source=OLD.id;
 UPDATE project_memory_events SET kind='shadow',target='',value='' WHERE target=OLD.id AND kind IN ('confirm','dispute');
END;
CREATE TRIGGER IF NOT EXISTS project_memory_edit AFTER UPDATE OF content,role,project_id ON chat_messages BEGIN
 DELETE FROM project_memory_events WHERE source=OLD.id;
 UPDATE project_memory_events SET kind='shadow',target='',value='' WHERE target=OLD.id AND kind IN ('confirm','dispute');
END;`

// Restrict authoritative writes to an explicit single-property statement.
// A conflicting declaration needs an explicit correction before it can take effect.
var projectStatement = regexp.MustCompile(`(?i)^(project fact|correction|confirm|dispute):\s*(?:the )?([a-z][a-z0-9 _-]{0,55}?)\s+(?:is|=)\s+([a-z0-9][a-z0-9_./:@+-]*(?: [a-z0-9_./:@+-]+){0,7})$`)
var scopedDeclaration = regexp.MustCompile(`(?i)^(our|this project's) ([a-z][a-z0-9 _-]{0,55}?) is ([a-z0-9][a-z0-9_./+-]*)$`)
var feedbackCue = regexp.MustCompile(`(?i)^(?:(?:project fact|correction|confirm|dispute):|(?:yes|no|thanks|correct|incorrect|that helped|that worked|that fixed it|it worked|that did not work|that didn't work|it didn't work|that is wrong|that's wrong|that was wrong|looks good)(?:$|[,;!]))`)
var projectSwitch = regexp.MustCompile(`(?i)^(?:correction:\s*)?(?:the |our )?([a-z][a-z0-9 _-]{0,55}?) (?:changed|switched) from ([a-z0-9_./+-]+) to ([a-z0-9_./+-]+)$`)
var propertyWords = regexp.MustCompile(`[a-z0-9_-]+`)
var memoryDate = regexp.MustCompile(`(?i)\b(as of|on|before) (\d{4}-\d{2}-\d{2})\b`)
var previousVersion = regexp.MustCompile(`(?i)\b(previous|previously|former|original|originally|before the (change|switch|correction)|used to)\b`)

var uncertainValue = regexp.MustCompile(`(?i)\b(maybe|possibly|probably|either|perhaps|or|unless|if|not sure)\b`)
var packagePreference = regexp.MustCompile(`(?i)^(?:for this project,? )?use (npm|pnpm|yarn|bun)(?: (?:for|in) this project| instead of (npm|pnpm|yarn|bun))?$`)
var effectiveDate = regexp.MustCompile(`(?i),? effective (\d{4}-\d{2}-\d{2})$`)

func recordProjectMemory(ctx context.Context, tx *sql.Tx, id, session, project, content string, observed time.Time) error {
	text := strings.TrimRight(strings.TrimSpace(content), ".!")
	kind, key, value, old := "", "", "", ""
	if m := effectiveDate.FindStringSubmatchIndex(text); m != nil {
		d, err := time.Parse("2006-01-02", text[m[2]:m[3]])
		if err == nil {
			observed = d
			text = text[:m[0]]
		}
	}
	switch {
	case packagePreference.MatchString(text):
		m := packagePreference.FindStringSubmatch(text)
		key, value, old = "package manager", m[1], m[2]
		kind = "project fact"
		if old != "" {
			kind = "correction"
		}
	case projectStatement.MatchString(text):
		m := projectStatement.FindStringSubmatch(text)
		kind, key, value = strings.ToLower(m[1]), strings.ToLower(m[2]), m[3]
	case scopedDeclaration.MatchString(text):
		m := scopedDeclaration.FindStringSubmatch(text)
		kind, key, value = "project fact", strings.ToLower(m[2]), m[3]
	case projectSwitch.MatchString(text):
		m := projectSwitch.FindStringSubmatch(text)
		kind, key, old, value = "correction", strings.ToLower(m[1]), m[2], m[3]
	default:
		if !feedbackCue.MatchString(text) {
			return nil
		}
		kind = "shadow"
	}
	if uncertainValue.MatchString(value) || len(value) > 200 {
		kind = "shadow"
	}
	var owner sql.NullInt64
	if err := tx.QueryRowContext(ctx, "SELECT user_id FROM chat_sessions WHERE id=?", session).Scan(&owner); err != nil {
		return err
	}
	var target, current string
	if key != "" {
		err := tx.QueryRowContext(ctx, `SELECT source,value FROM project_memory_events WHERE owner IS ? AND project=? AND property=? AND kind IN ('project fact','correction') AND effective<=? ORDER BY effective DESC,rowid DESC LIMIT 1`, owner, project, key, observed.UnixNano()).Scan(&target, &current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		switch kind {
		case "project fact":
			if target != "" {
				kind = "shadow"
			}
		case "correction":
			if target == "" || old != "" && !strings.EqualFold(current, old) {
				kind = "shadow"
			}
		case "confirm", "dispute":
			if target == "" || !strings.EqualFold(current, value) {
				kind = "shadow"
			}
		}
	}
	if kind == "shadow" {
		target = ""
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO project_memory_events(source,owner,project,property,value,kind,target,effective) VALUES(?,?,?,?,?,?,?,?)`, id, owner, project, key, value, kind, target, observed.UnixNano())
	return err
}

// ProjectMemoryVersions returns at most one effective version per named property.
// Feedback applies only to the exact source version it addressed.
func (s *sqliteChatStore) ProjectMemoryVersions(ctx context.Context, owner *int64, project, question string, now time.Time) ([]persistence.ChatMessage, error) {
	return projectMemoryVersions(ctx, s.db, owner, project, question, "", now)
}
func projectMemoryVersions(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, owner *int64, project, question, key string, now time.Time) ([]persistence.ChatMessage, error) {
	if project == "" {
		return nil, nil
	}
	cutoff := now.UnixNano()
	reason := "Latest effective version"
	if m := memoryDate.FindStringSubmatch(question); m != nil {
		d, err := time.Parse("2006-01-02", m[2])
		if err != nil {
			return nil, nil
		}
		if !strings.EqualFold(m[1], "before") {
			d = d.AddDate(0, 0, 1)
		}
		reason = "Effective " + strings.ToLower(m[1]) + " " + m[2]
		cutoff = min(cutoff, d.UnixNano()-1)
	}
	rank := 1
	order := "DESC"
	if previousVersion.MatchString(question) && !memoryDate.MatchString(question) {
		if strings.Contains(strings.ToLower(question), "original") {
			order = "ASC"
			reason = "Original version"
		} else {
			rank = 2
			reason = "Previous effective version"
		}
	}
	rows, err := db.QueryContext(ctx, `WITH versions AS (
 SELECT *,row_number() OVER(PARTITION BY property ORDER BY effective `+order+`,rowid `+order+`) AS n
 FROM project_memory_events WHERE owner IS ? AND project=? AND effective<=? AND kind IN ('project fact','correction')
 AND (?='' OR property=?) AND instr(?, ' '||property||' ')>0)
 SELECT v.source,COALESCE(f.source,v.source),COALESCE(m.session_id,i.session),v.property,v.value,COALESCE(f.effective,v.effective),COALESCE(f.kind,'')
 FROM versions v LEFT JOIN project_memory_events f ON f.source=(
 SELECT event.source FROM project_memory_events event WHERE event.target=v.source AND event.kind IN ('confirm','dispute')
 AND event.effective<=? ORDER BY event.effective DESC,event.rowid DESC LIMIT 1)
 LEFT JOIN chat_messages m ON m.id=COALESCE(f.source,v.source) LEFT JOIN inspector_memory_sources i ON i.source=COALESCE(f.source,v.source) WHERE n=? AND (m.id IS NOT NULL OR i.source IS NOT NULL) ORDER BY v.property LIMIT 8`, owner, project, cutoff, key, key, " "+questionWords(question)+" ", cutoff, rank)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []persistence.ChatMessage
	for rows.Next() {
		var m persistence.ChatMessage
		var version, k, v, f string
		var ts int64
		if err = rows.Scan(&version, &m.ID, &m.SessionID, &k, &v, &ts, &f); err != nil {
			return nil, err
		}
		m.CreatedAt = time.Unix(0, ts)
		m.Content = fmt.Sprintf("Project record: %s = %s.", k, v)
		if f == "dispute" {
			m.Content = fmt.Sprintf("Project record: %s is disputed; no confirmed value.", k)
		}
		why := reason + " for the named project property"
		if f != "" {
			why += " (" + f + ")"
		}
		m.ProjectEvidence = []persistence.ProjectEvidence{{Version: version, Reason: why}}
		result = append(result, m)
	}
	return result, rows.Err()
}

// StoresProjectFeedback indicates that scoped user feedback is captured by the SQLite chat store.
func (*sqliteEvolvingMemoryStore) StoresProjectFeedback() {}
