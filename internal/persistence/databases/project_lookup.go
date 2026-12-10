package databases

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
	"time"

	"manifold/internal/persistence"
)

// Match a direct request for one property. Explanations, comparisons and
// compound requests still use normal conversation retrieval.
const lookupPrefix = `^(?:(?:what|which)(?: is| was| are| were| s)? |tell me |remind me (?:of )?)?(?:the |our )?`
const temporalQualifier = `(?:now|today|currently|previously|originally|before the (?:change|switch|correction)|(?:as of|on|before) [0-9]{4}-[0-9]{2}-[0-9]{2})`
const suggested = `(?:proposed|suggested|recommended)`

var factLookup = regexp.MustCompile(lookupPrefix +
	`(?:(?:current|effective|original|previous|recorded) )?PROPERTY(?: (?:value|setting))?` +
	`(?: (?:are we using|is in force|is current|do we use))?(?: ` + temporalQualifier + `)?$`)
var proposalLookup = regexp.MustCompile(lookupPrefix + `(?:` +
	suggested + ` (?:change (?:for|to) (?:the |our )?)?PROPERTY(?: (?:value|change))?|` +
	`PROPERTY (?:value |change )?(?:(?:was|is) )?` + suggested + `|` +
	`PROPERTY did (?:we|i|you) (?:propose|suggest|recommend)|` +
	`(?:(?:change|value|replacement) )?(?:(?:was|is) )?` + suggested + ` (?:for|to) (?:the |our )?PROPERTY)$`)

var proposalLanguage = regexp.MustCompile(`(?i)\b(propos(e|ed|ing|al)|suggest(ed|ion)?|recommend(ed)?|instead|should (?:be|use|switch)|switch to|actually|let.s use|could use|how about)\b`)
var askingAboutProposal = regexp.MustCompile(`(?i)^(?:what|which|who|when|why|was|did|is|has|have|could you|can you|do you)\b`)
var indirectProposal = regexp.MustCompile(`(?i)^(?:that one|that|it|this one|we should|actually[, ]|instead[, ]|i (?:propose|suggest|recommend)|let.s use|how about)\b`)

func questionWords(s string) string {
	return strings.Join(propertyWords.FindAllString(strings.ToLower(s), -1), " ")
}

// DirectProjectEvidence also reports a handled lookup with no surviving source.
// Such a question cannot be answered by substituting an arbitrary transcript hit.
func (s *sqliteChatStore) DirectProjectEvidence(ctx context.Context, owner *int64, project, question, prior string, now time.Time) ([]persistence.ChatMessage, bool, error) {
	words := questionWords(question)
	if project == "" || len(words) > 220 {
		return nil, false, nil
	}
	subject := words
	followup := false
	switch words {
	case "what change was proposed", "what was proposed", "what was suggested", "what change was suggested":

		subject = questionWords(prior)
		followup = true
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, false, err
	}
	defer rollbackQuietly(tx)
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT property FROM project_memory_events WHERE owner IS ? AND project=? AND property<>'' AND kind IN ('project fact','correction','forgotten') AND (? OR instr(?,' '||property||' ')>0) ORDER BY length(property) DESC`, owner, project, followup && subject == "", " "+subject+" ")
	if err != nil {
		return nil, false, err
	}
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return nil, false, err
		}
		keys = append(keys, key)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, false, err
	}
	rows.Close()
	for _, key := range keys {
		pattern := strings.TrimSpace(strings.ReplaceAll(" "+words+" ", " "+key+" ", " PROPERTY "))
		if followup && len(keys) != 1 {
			return nil, true, nil
		}
		if followup || proposalLookup.MatchString(pattern) {
			proposals, err := projectProposal(ctx, tx, owner, project, key, now)
			return proposals, true, err
		}
		if factLookup.MatchString(pattern) {
			facts, err := projectMemoryVersions(ctx, tx, owner, project, question, key, now)
			return facts, true, err
		}
	}
	return nil, false, nil
}

// Look only at the user's own words. A pronoun can inherit a property from
// the immediately preceding assistant reply when it has a single fact source.
func projectProposal(ctx context.Context, tx *sql.Tx, owner *int64, project, key string, now time.Time) ([]persistence.ChatMessage, error) {
	rows, err := tx.QueryContext(ctx, `WITH facts AS (
 SELECT v.source,v.property,v.effective FROM feedback_shadow_scoped_versions v WHERE v.owner IS ? AND v.project=?
 ), scoped AS (
 SELECT u.id,u.session_id,u.content,u.created_at,u.rowid AS seq,
 (SELECT a.id FROM chat_messages a WHERE a.session_id=u.session_id AND
 (julianday(a.created_at)<julianday(u.created_at) OR (julianday(a.created_at)=julianday(u.created_at) AND a.rowid<u.rowid))
 ORDER BY julianday(a.created_at) DESC,a.rowid DESC LIMIT 1) AS prev
 FROM chat_messages u JOIN chat_sessions s ON s.id=u.session_id WHERE u.role='user' AND u.project_id=? AND s.user_id IS ?
 AND julianday(u.created_at)<=julianday(?) AND NOT EXISTS(SELECT 1 FROM project_memory_events e WHERE e.source=u.id AND e.kind<>'shadow')
 AND EXISTS(SELECT 1 FROM facts f WHERE f.property=? AND f.effective/1e9 <= (julianday(u.created_at)-2440587.5)*86400+0.001)
 )
 SELECT u.id,u.session_id,u.content,u.created_at,(
 SELECT count(DISTINCT f.property)=1 AND min(f.property)=? FROM facts f
 WHERE a.id IS NOT NULL AND (EXISTS(SELECT 1 FROM inspector_prompt_versions r WHERE r.answer=a.id AND r.version=f.source)
 OR EXISTS(SELECT 1 FROM project_memory_events e WHERE e.source=a.id AND e.kind='context' AND e.target=f.source)
 OR instr(' '||lower(a.content)||' ',' '||f.property||' ')>0)
 ) FROM scoped u LEFT JOIN chat_messages a ON a.id=u.prev AND a.role='assistant' AND a.project_id=?
 ORDER BY julianday(u.created_at) DESC,u.seq DESC`, owner, project, project, owner, sqliteTime{Time: now}, key, key, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m persistence.ChatMessage
		var ts sqliteTime
		var linked sql.NullBool
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Content, &ts, &linked); err != nil {
			return nil, err
		}
		text := strings.TrimSpace(m.Content)
		if !proposalLanguage.MatchString(text) || askingAboutProposal.MatchString(text) {
			continue
		}
		named := strings.Contains(" "+questionWords(text)+" ", " "+key+" ")
		if !named && !(linked.Bool && indirectProposal.MatchString(text)) {
			continue
		}
		m.Role = "proposal"
		m.CreatedAt = ts.Time
		m.Content = "User-proposed change to " + key + ": " + text
		return []persistence.ChatMessage{m}, nil
	}
	return nil, rows.Err()
}
