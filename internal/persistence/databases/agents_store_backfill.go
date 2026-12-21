package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"manifold/internal/persistence"
	"manifold/internal/secrets"
)

type agentSecretRecord struct {
	ID           int64
	UserID       int64
	Name         string
	APIKey       string
	ExtraHeaders map[string]string
}

func backfillSQLiteAgentSecrets(ctx context.Context, db *sql.DB, codec secrets.Codec) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT id, user_id, name, api_key, extra_headers FROM agents`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	records, err := scanAgentSecretRecords(rows)
	if err != nil {
		return err
	}

	for _, record := range records {
		if !agentRecordNeedsBackfill(codec, record) {
			continue
		}
		encrypted, err := encryptAgentForStore(codec, record.UserID, persistence.Agent{
			UserID:       record.UserID,
			Name:         record.Name,
			APIKey:       record.APIKey,
			ExtraHeaders: record.ExtraHeaders,
		})
		if err != nil {
			return fmt.Errorf("backfill agent secrets id=%d: %w", record.ID, err)
		}
		headers, _ := json.Marshal(encrypted.ExtraHeaders)
		if _, err := tx.ExecContext(ctx, `UPDATE agents SET api_key = ?, extra_headers = ? WHERE id = ?`, encrypted.APIKey, string(headers), record.ID); err != nil {
			return fmt.Errorf("update agent secret backfill id=%d: %w", record.ID, err)
		}
	}
	return tx.Commit()
}

func scanAgentSecretRecords(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]agentSecretRecord, error) {
	var records []agentSecretRecord
	for rows.Next() {
		var record agentSecretRecord
		var headers []byte
		if err := rows.Scan(&record.ID, &record.UserID, &record.Name, &record.APIKey, &headers); err != nil {
			return nil, err
		}
		if len(headers) > 0 {
			if err := json.Unmarshal(headers, &record.ExtraHeaders); err != nil {
				return nil, fmt.Errorf("agent extra_headers id=%d: %w", record.ID, err)
			}
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func agentRecordNeedsBackfill(codec secrets.Codec, record agentSecretRecord) bool {
	if record.APIKey != "" && !codec.IsSealed(record.APIKey) {
		return true
	}
	for _, value := range record.ExtraHeaders {
		if value != "" && !codec.IsSealed(value) {
			return true
		}
	}
	return false
}
