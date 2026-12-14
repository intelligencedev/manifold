package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"manifold/internal/persistence"
	"manifold/internal/secrets"

	"github.com/jackc/pgx/v5/pgxpool"
)

type specialistSecretRecord struct {
	ID           int64
	UserID       int64
	Name         string
	APIKey       string
	ExtraHeaders map[string]string
}

func backfillSQLiteSpecialistSecrets(ctx context.Context, db *sql.DB, codec secrets.Codec) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT id, user_id, name, api_key, extra_headers FROM specialists`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	records, err := scanSpecialistSecretRecords(rows)
	if err != nil {
		return err
	}

	for _, record := range records {
		if !specialistRecordNeedsBackfill(codec, record) {
			continue
		}
		encrypted, err := encryptSpecialistForStore(codec, record.UserID, persistence.Specialist{
			UserID:       record.UserID,
			Name:         record.Name,
			APIKey:       record.APIKey,
			ExtraHeaders: record.ExtraHeaders,
		})
		if err != nil {
			return fmt.Errorf("backfill specialist secrets id=%d: %w", record.ID, err)
		}
		headers, _ := json.Marshal(encrypted.ExtraHeaders)
		if _, err := tx.ExecContext(ctx, `UPDATE specialists SET api_key = ?, extra_headers = ? WHERE id = ?`, encrypted.APIKey, string(headers), record.ID); err != nil {
			return fmt.Errorf("update specialist secret backfill id=%d: %w", record.ID, err)
		}
	}
	return tx.Commit()
}

func backfillPostgresSpecialistSecrets(ctx context.Context, pool *pgxpool.Pool, codec secrets.Codec) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `SELECT id, user_id, name, api_key, extra_headers FROM specialists`)
	if err != nil {
		return err
	}
	defer rows.Close()
	records, err := scanSpecialistSecretRecords(rows)
	if err != nil {
		return err
	}

	for _, record := range records {
		if !specialistRecordNeedsBackfill(codec, record) {
			continue
		}
		encrypted, err := encryptSpecialistForStore(codec, record.UserID, persistence.Specialist{
			UserID:       record.UserID,
			Name:         record.Name,
			APIKey:       record.APIKey,
			ExtraHeaders: record.ExtraHeaders,
		})
		if err != nil {
			return fmt.Errorf("backfill specialist secrets id=%d: %w", record.ID, err)
		}
		headers, _ := json.Marshal(encrypted.ExtraHeaders)
		if _, err := tx.Exec(ctx, `UPDATE specialists SET api_key = $1, extra_headers = $2 WHERE id = $3`, encrypted.APIKey, headers, record.ID); err != nil {
			return fmt.Errorf("update specialist secret backfill id=%d: %w", record.ID, err)
		}
	}
	return tx.Commit(ctx)
}

func scanSpecialistSecretRecords(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]specialistSecretRecord, error) {
	var records []specialistSecretRecord
	for rows.Next() {
		var record specialistSecretRecord
		var headers []byte
		if err := rows.Scan(&record.ID, &record.UserID, &record.Name, &record.APIKey, &headers); err != nil {
			return nil, err
		}
		if len(headers) > 0 {
			if err := json.Unmarshal(headers, &record.ExtraHeaders); err != nil {
				return nil, fmt.Errorf("specialist extra_headers id=%d: %w", record.ID, err)
			}
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func specialistRecordNeedsBackfill(codec secrets.Codec, record specialistSecretRecord) bool {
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
