package database

import (
	"context"
	"time"

	"github.com/gateixeira/live-actions/models"
)

// RunReconciliationCandidate is a snapshot of a nonterminal run. The raw
// timestamp is retained for a compare-and-set write after network I/O.
type RunReconciliationCandidate struct {
	ID         int64
	HTMLURL    string
	Status     models.JobStatus
	UpdatedRaw string
	CreatedRaw string
	ObservedAt time.Time
}

// RunReconciliationUpperID captures the finite upper bound for a scan.
func (db *DBWrapper) RunReconciliationUpperID(ctx context.Context) (int64, error) {
	var id int64
	err := db.readDB.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) FROM workflow_runs").Scan(&id)
	return id, err
}

// ListRunReconciliationCandidates returns at most limit aged nonterminal runs
// in ascending ID order, within the interval (afterID, throughID]. The age
// cutoff uses the stored update timestamp or falls back to the creation time.
// Each candidate retains the snapshot needed for a guarded completion write.
func (db *DBWrapper) ListRunReconciliationCandidates(ctx context.Context, cutoff time.Time, afterID, throughID int64, limit int) ([]RunReconciliationCandidate, error) {
	rows, err := db.readDB.QueryContext(ctx, `
		SELECT id, COALESCE(html_url, ''), status, COALESCE(updated_at, ''), created_at
		FROM workflow_runs
		WHERE id > ? AND id <= ? AND status IN ('requested', 'in_progress')
		  AND julianday(COALESCE(NULLIF(updated_at, ''), created_at)) <= julianday(?)
		ORDER BY id LIMIT ?`, afterID, throughID, cutoff.UTC().Format(time.RFC3339), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var candidates []RunReconciliationCandidate
	for rows.Next() {
		var candidate RunReconciliationCandidate
		if err := rows.Scan(&candidate.ID, &candidate.HTMLURL, &candidate.Status, &candidate.UpdatedRaw, &candidate.CreatedRaw); err != nil {
			return nil, err
		}
		raw := candidate.UpdatedRaw
		if raw == "" {
			raw = candidate.CreatedRaw
		}
		candidate.ObservedAt = parseTime(raw)
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

// CompleteReconciledRun cannot create rows or overwrite an already completed
// run. It rejects outdated snapshots and concurrent webhook progress.
func (db *DBWrapper) CompleteReconciledRun(ctx context.Context, candidate RunReconciliationCandidate, conclusion string, updatedAt, runStartedAt time.Time) (bool, error) {
	if conclusion == "" || updatedAt.IsZero() || candidate.ObservedAt.IsZero() || updatedAt.Before(candidate.ObservedAt) {
		return false, nil
	}
	result, err := db.writeDB.ExecContext(ctx, `
		UPDATE workflow_runs
		SET status = 'completed', conclusion = ?, updated_at = ?,
		    run_started_at = COALESCE(?, run_started_at)
		WHERE id = ? AND status = ? AND status IN ('requested', 'in_progress')
		  AND COALESCE(updated_at, '') = ? AND created_at = ?
		  AND COALESCE(html_url, '') = ?`,
		conclusion, updatedAt.UTC().Format(time.RFC3339), formatNullableTime(runStartedAt.UTC()),
		candidate.ID, candidate.Status, candidate.UpdatedRaw, candidate.CreatedRaw, candidate.HTMLURL)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}
