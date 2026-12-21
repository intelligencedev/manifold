package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"manifold/internal/persistence"
)

type sqliteTeamStore struct {
	db     *sql.DB
	schema schemaOnce
}

func NewSQLiteAgentTeamsStore(db *sql.DB) persistence.AgentTeamsStore {
	return &sqliteTeamStore{db: db}
}

func (s *sqliteTeamStore) Init(ctx context.Context) error {
	if s.db == nil {
		return errors.New("sqlite agent teams store requires db")
	}
	return s.schema.Do(func() error {
		if err := migrateLegacySQLiteTable(ctx, s.db, "specialist_groups", "agent_groups"); err != nil {
			return err
		}
		if err := migrateLegacySQLiteTable(ctx, s.db, "specialist_group_memberships", "agent_group_memberships"); err != nil {
			return err
		}
		if err := migrateLegacySQLiteColumn(ctx, s.db, "agent_group_memberships", "specialist_name", "agent_name"); err != nil {
			return err
		}
		_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS agent_groups (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL DEFAULT 0,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	orchestrator_name TEXT NOT NULL DEFAULT '',
	orchestrator TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(orchestrator)),
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	UNIQUE(user_id, name)
);
CREATE TABLE IF NOT EXISTS agent_group_memberships (
	user_id INTEGER NOT NULL DEFAULT 0,
	group_id INTEGER NOT NULL REFERENCES agent_groups(id) ON DELETE CASCADE,
	agent_name TEXT NOT NULL,
	PRIMARY KEY(user_id, group_id, agent_name)
);
CREATE INDEX IF NOT EXISTS agent_groups_user_name_idx ON agent_groups(user_id, name);
`)
		return err
	})
}

func (s *sqliteTeamStore) List(ctx context.Context, userID int64) ([]persistence.AgentTeam, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, user_id, name, description, orchestrator_name, orchestrator, created_at, updated_at
FROM agent_groups
WHERE user_id = ?
ORDER BY LOWER(name)`, userID)
	if err != nil {
		return nil, err
	}
	out := []persistence.AgentTeam{}
	for rows.Next() {
		team, err := scanSQLiteAgentTeam(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, team)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	membersByID, err := s.membersByTeamID(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Members = membersByID[out[i].ID]
		if out[i].Members == nil {
			out[i].Members = []string{}
		}
	}
	return out, nil
}

func (s *sqliteTeamStore) GetByName(ctx context.Context, userID int64, name string) (persistence.AgentTeam, bool, error) {
	if err := s.Init(ctx); err != nil {
		return persistence.AgentTeam{}, false, err
	}
	row := s.db.QueryRowContext(ctx, `
SELECT id, user_id, name, description, orchestrator_name, orchestrator, created_at, updated_at
FROM agent_groups
WHERE user_id = ? AND LOWER(name) = LOWER(?)`, userID, name)
	team, err := scanSQLiteAgentTeam(row)
	if errors.Is(err, sql.ErrNoRows) {
		return persistence.AgentTeam{}, false, nil
	}
	if err != nil {
		return persistence.AgentTeam{}, false, err
	}
	team.Members = s.membersForTeam(ctx, userID, team.ID)
	return team, true, nil
}

func (s *sqliteTeamStore) Upsert(ctx context.Context, teamUserID int64, team persistence.AgentTeam) (persistence.AgentTeam, error) {
	if strings.TrimSpace(team.Name) == "" {
		return persistence.AgentTeam{}, errors.New("name required")
	}
	if err := s.Init(ctx); err != nil {
		return persistence.AgentTeam{}, err
	}
	orch, _ := json.Marshal(team.Orchestrator)
	now := time.Now().UTC()
	row := s.db.QueryRowContext(ctx, `
INSERT INTO agent_groups(user_id, name, description, orchestrator_name, orchestrator, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(user_id, name) DO UPDATE SET
	description = excluded.description,
	orchestrator_name = excluded.orchestrator_name,
	orchestrator = excluded.orchestrator,
	updated_at = excluded.updated_at
RETURNING id, created_at, updated_at`, teamUserID, team.Name, team.Description, team.OrchestratorName, string(orch), now, now)
	if err := row.Scan(&team.ID, &team.CreatedAt, &team.UpdatedAt); err != nil {
		return persistence.AgentTeam{}, err
	}
	team.UserID = teamUserID
	if team.Members != nil {
		if err := s.replaceMembers(ctx, teamUserID, team.ID, team.Members); err != nil {
			return persistence.AgentTeam{}, err
		}
	}
	team.Members = s.membersForTeam(ctx, teamUserID, team.ID)
	return team, nil
}

func (s *sqliteTeamStore) Delete(ctx context.Context, userID int64, name string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM agent_groups WHERE user_id = ? AND LOWER(name) = LOWER(?)`, userID, name)
	return err
}

func (s *sqliteTeamStore) AddMember(ctx context.Context, userID int64, teamName string, agentName string) error {
	if strings.TrimSpace(teamName) == "" || strings.TrimSpace(agentName) == "" {
		return errors.New("team and agent required")
	}
	if err := s.Init(ctx); err != nil {
		return err
	}
	teamID, ok, err := s.teamID(ctx, userID, teamName)
	if err != nil {
		return err
	}
	if !ok {
		return persistence.ErrNotFound
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO agent_group_memberships(user_id, group_id, agent_name)
VALUES(?, ?, ?)
ON CONFLICT DO NOTHING`, userID, teamID, agentName)
	return err
}

func (s *sqliteTeamStore) RemoveMember(ctx context.Context, userID int64, teamName string, agentName string) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	teamID, ok, err := s.teamID(ctx, userID, teamName)
	if err != nil || !ok {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM agent_group_memberships WHERE user_id = ? AND group_id = ? AND agent_name = ?`, userID, teamID, agentName)
	return err
}

func (s *sqliteTeamStore) ListMemberships(ctx context.Context, userID int64) (map[string][]string, error) {
	if err := s.Init(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT m.agent_name, g.name
FROM agent_group_memberships m
JOIN agent_groups g ON g.id = m.group_id AND g.user_id = m.user_id
WHERE m.user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var agentName, teamName string
		if err := rows.Scan(&agentName, &teamName); err != nil {
			return nil, err
		}
		out[agentName] = append(out[agentName], teamName)
	}
	for agentName := range out {
		sortStrings(out[agentName])
	}
	return out, rows.Err()
}

func (s *sqliteTeamStore) replaceMembers(ctx context.Context, userID int64, teamID int64, members []string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM agent_group_memberships WHERE user_id = ? AND group_id = ?`, userID, teamID); err != nil {
		return err
	}
	for _, member := range members {
		member = strings.TrimSpace(member)
		if member == "" {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `
INSERT INTO agent_group_memberships(user_id, group_id, agent_name)
VALUES(?, ?, ?)
ON CONFLICT DO NOTHING`, userID, teamID, member); err != nil {
			return err
		}
	}
	return nil
}

func (s *sqliteTeamStore) teamID(ctx context.Context, userID int64, name string) (int64, bool, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM agent_groups WHERE user_id = ? AND LOWER(name) = LOWER(?)`, userID, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func (s *sqliteTeamStore) membersForTeam(ctx context.Context, userID int64, teamID int64) []string {
	rows, err := s.db.QueryContext(ctx, `
SELECT agent_name
FROM agent_group_memberships
WHERE user_id = ? AND group_id = ?
ORDER BY LOWER(agent_name)`, userID, teamID)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var member string
		if err := rows.Scan(&member); err == nil {
			out = append(out, member)
		}
	}
	sortStrings(out)
	return out
}

func (s *sqliteTeamStore) membersByTeamID(ctx context.Context, userID int64) (map[int64][]string, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT group_id, agent_name
FROM agent_group_memberships
WHERE user_id = ?
ORDER BY group_id, LOWER(agent_name)`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var teamID int64
		var member string
		if err := rows.Scan(&teamID, &member); err != nil {
			return nil, err
		}
		out[teamID] = append(out[teamID], member)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for teamID := range out {
		sortStrings(out[teamID])
	}
	return out, nil
}

func scanSQLiteAgentTeam(row interface{ Scan(dest ...any) error }) (persistence.AgentTeam, error) {
	var team persistence.AgentTeam
	var orchestrator string
	if err := row.Scan(&team.ID, &team.UserID, &team.Name, &team.Description, &team.OrchestratorName, &orchestrator, &team.CreatedAt, &team.UpdatedAt); err != nil {
		return persistence.AgentTeam{}, err
	}
	_ = json.Unmarshal([]byte(orchestrator), &team.Orchestrator)
	return team, nil
}

type memTeamStore struct {
	teams       map[int64]map[string]persistence.AgentTeam
	memberships map[int64]map[string]map[string]struct{}
}

func (s *memTeamStore) Init(ctx context.Context) error { return nil }

func (s *memTeamStore) List(ctx context.Context, userID int64) ([]persistence.AgentTeam, error) {
	userTeams := s.teams[userID]
	if userTeams == nil {
		return []persistence.AgentTeam{}, nil
	}
	out := make([]persistence.AgentTeam, 0, len(userTeams))
	for _, g := range userTeams {
		g.Members = s.membersForTeam(userID, g.Name)
		out = append(out, g)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && strings.ToLower(out[j].Name) < strings.ToLower(out[j-1].Name); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

func (s *memTeamStore) GetByName(ctx context.Context, userID int64, name string) (persistence.AgentTeam, bool, error) {
	if userTeams := s.teams[userID]; userTeams != nil {
		// Case-insensitive lookup
		for key, g := range userTeams {
			if strings.EqualFold(key, name) {
				g.Members = s.membersForTeam(userID, key)
				return g, true, nil
			}
		}
	}
	return persistence.AgentTeam{}, false, nil
}

func (s *memTeamStore) Upsert(ctx context.Context, userID int64, g persistence.AgentTeam) (persistence.AgentTeam, error) {
	if strings.TrimSpace(g.Name) == "" {
		return persistence.AgentTeam{}, errors.New("name required")
	}
	if s.teams[userID] == nil {
		s.teams[userID] = map[string]persistence.AgentTeam{}
	}
	if g.CreatedAt.IsZero() {
		g.CreatedAt = time.Now().UTC()
	}
	g.UpdatedAt = time.Now().UTC()
	g.UserID = userID
	s.teams[userID][g.Name] = g
	if g.Members != nil {
		_ = s.replaceMembers(userID, g.Name, g.Members)
	}
	g.Members = s.membersForTeam(userID, g.Name)
	return g, nil
}

func (s *memTeamStore) Delete(ctx context.Context, userID int64, name string) error {
	if s.teams[userID] != nil {
		delete(s.teams[userID], name)
	}
	if s.memberships[userID] != nil {
		delete(s.memberships[userID], name)
	}
	return nil
}

func (s *memTeamStore) AddMember(ctx context.Context, userID int64, teamName string, agentName string) error {
	if strings.TrimSpace(teamName) == "" || strings.TrimSpace(agentName) == "" {
		return errors.New("team and agent required")
	}
	if s.memberships[userID] == nil {
		s.memberships[userID] = map[string]map[string]struct{}{}
	}
	if s.memberships[userID][teamName] == nil {
		s.memberships[userID][teamName] = map[string]struct{}{}
	}
	s.memberships[userID][teamName][agentName] = struct{}{}
	return nil
}

func (s *memTeamStore) RemoveMember(ctx context.Context, userID int64, teamName string, agentName string) error {
	if s.memberships[userID] == nil || s.memberships[userID][teamName] == nil {
		return nil
	}
	delete(s.memberships[userID][teamName], agentName)
	return nil
}

func (s *memTeamStore) ListMemberships(ctx context.Context, userID int64) (map[string][]string, error) {
	out := map[string][]string{}
	for teamName, members := range s.memberships[userID] {
		for member := range members {
			out[member] = append(out[member], teamName)
		}
	}
	for member := range out {
		sortStrings(out[member])
	}
	return out, nil
}

func (s *memTeamStore) replaceMembers(userID int64, teamName string, members []string) error {
	if s.memberships[userID] == nil {
		s.memberships[userID] = map[string]map[string]struct{}{}
	}
	memberSet := map[string]struct{}{}
	for _, m := range members {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		memberSet[m] = struct{}{}
	}
	s.memberships[userID][teamName] = memberSet
	return nil
}

func (s *memTeamStore) membersForTeam(userID int64, teamName string) []string {
	members := s.memberships[userID][teamName]
	if members == nil {
		return []string{}
	}
	out := make([]string, 0, len(members))
	for member := range members {
		out = append(out, member)
	}
	sortStrings(out)
	return out
}

func sortStrings(items []string) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && strings.ToLower(items[j]) < strings.ToLower(items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}
