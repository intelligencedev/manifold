package databases

import (
	"context"
)

func (s *PlaygroundStore) DeletePrompt(ctx context.Context, id string) error {
	uid := userIDFromContext(ctx)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuietly(tx)
	if _, err := tx.ExecContext(ctx, `DELETE FROM playground_prompt_versions WHERE prompt_id=? AND user_id=?`, id, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM playground_prompts WHERE id=? AND user_id=?`, id, uid); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteDataset removes dataset metadata, snapshots and rows.
func (s *PlaygroundStore) DeleteDataset(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuietly(tx)
	uid := userIDFromContext(ctx)
	if _, err = tx.ExecContext(ctx, `DELETE FROM playground_rows WHERE dataset_id=? AND user_id=?`, id, uid); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM playground_snapshots WHERE dataset_id=? AND user_id=?`, id, uid); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM playground_datasets WHERE id=? AND user_id=?`, id, uid); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteExperiment removes an experiment and its runs/results.
func (s *PlaygroundStore) DeleteExperiment(ctx context.Context, id string) error {
	return s.deleteSQLiteExperiment(ctx, id)
}

func (s *PlaygroundStore) deleteSQLiteExperiment(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuietly(tx)
	uid := userIDFromContext(ctx)
	rows, err := tx.QueryContext(ctx, `SELECT id FROM playground_runs WHERE experiment_id=? AND user_id=?`, id, uid)
	if err != nil {
		return err
	}
	var runIDs []string
	for rows.Next() {
		var rid string
		if scanErr := rows.Scan(&rid); scanErr != nil {
			_ = rows.Close()
			return scanErr
		}
		runIDs = append(runIDs, rid)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, rid := range runIDs {
		if _, err = tx.ExecContext(ctx, `DELETE FROM playground_run_results WHERE run_id=? AND user_id=?`, rid, uid); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM playground_runs WHERE experiment_id=? AND user_id=?`, id, uid); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM playground_experiments WHERE id=? AND user_id=?`, id, uid); err != nil {
		return err
	}
	return tx.Commit()
}
