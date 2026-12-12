package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/gateixeira/live-actions/models"
	"github.com/gateixeira/live-actions/pkg/logger"
	"go.uber.org/zap"
)

// labelsToJSON converts a string slice to a JSON string for storage
func labelsToJSON(labels []string) string {
	if labels == nil {
		labels = []string{}
	}
	b, _ := json.Marshal(labels)
	return string(b)
}

// labelsFromJSON converts a JSON string back to a string slice
func labelsFromJSON(s string) []string {
	var labels []string
	if s == "" {
		return []string{}
	}
	if err := json.Unmarshal([]byte(s), &labels); err != nil {
		logger.Logger.Warn("Failed to parse labels JSON", zap.String("input", s), zap.Error(err))
		return []string{}
	}
	if labels == nil {
		return []string{}
	}
	return labels
}

// AddOrUpdateJob adds or updates a workflow job, enforcing the lifecycle
// transition rules so the typed-table write is order-independent. Returns
// (updated, error) where updated indicates whether the row was actually
// changed; a rejected transition (e.g. a late lower-priority event) returns
// (false, nil), not an error.
//
// Transition rules:
//   - existing absent: insert
//   - incoming status unknown: reject (false, nil)
//   - existing terminal AND incoming status equals existing: idempotent no-op
//     (false, nil); the row is already at the right final state
//   - existing terminal AND incoming status differs: reject (false, nil) so a
//     late `cancelled` cannot overwrite a recorded `completed` and vice versa
//   - existing non-terminal AND incoming priority < existing priority:
//     reject (false, nil), preserving lifecycle monotonicity
//   - otherwise: apply the upsert
//
// `eventTimestamp` is currently informational; ordering is decided by
// status priority, not wall-clock timestamps.
func (db *DBWrapper) AddOrUpdateJob(ctx context.Context, workflowJob models.WorkflowJob, eventTimestamp time.Time) (bool, error) {
	incomingPrio, ok := models.JobStatusPriority(workflowJob.Status)
	if !ok {
		// Defence in depth: handlers reject unknown statuses up-front, but
		// callers (tests, future code paths) might not.
		return false, nil
	}

	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		time.Sleep(time.Millisecond * 100)
		return false, fmt.Errorf("failed to start transaction: %w", err)
	}

	var existingStatus string
	err = tx.QueryRow(`SELECT status FROM workflow_jobs WHERE id = ?`, workflowJob.ID).
		Scan(&existingStatus)
	if err != nil && err != sql.ErrNoRows {
		_ = tx.Rollback()
		return false, fmt.Errorf("failed to load existing job status: %w", err)
	}

	if err == nil {
		// Row exists: enforce transition rules.
		existing := models.JobStatus(existingStatus)
		existingPrio, existingKnown := models.JobStatusPriority(existing)
		switch {
		case models.IsTerminalJobStatus(existing) && existing == workflowJob.Status:
			// Idempotent replay of the final state — nothing to do.
			_ = tx.Rollback()
			return false, nil
		case models.IsTerminalJobStatus(existing):
			// Different terminal or any progression away from terminal:
			// reject so the historical record is preserved.
			_ = tx.Rollback()
			return false, nil
		case existingKnown && incomingPrio < existingPrio:
			// Older lifecycle event arriving late — drop it.
			_ = tx.Rollback()
			return false, nil
		}
	}

	_, err = tx.Exec(
		`INSERT INTO workflow_jobs (id, name, status, labels, html_url, conclusion, created_at, started_at, completed_at, updated_at, run_id) 
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, datetime('now'), ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			status = excluded.status,
			labels = excluded.labels,
			html_url = excluded.html_url,
			conclusion = excluded.conclusion,
			created_at = excluded.created_at,
			started_at = excluded.started_at,
			completed_at = excluded.completed_at,
			updated_at = datetime('now'),
			run_id = excluded.run_id`,
		workflowJob.ID, string(workflowJob.Name), string(workflowJob.Status), labelsToJSON(workflowJob.Labels),
		workflowJob.HtmlUrl, string(workflowJob.Conclusion), workflowJob.CreatedAt.Format(time.RFC3339), formatNullableTime(workflowJob.StartedAt), formatNullableTime(workflowJob.CompletedAt), workflowJob.RunID,
	)

	if err != nil {
		_ = tx.Rollback()
		return false, fmt.Errorf("failed to execute upsert: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return true, nil
}

// AddOrUpdateRun adds or updates a workflow run, enforcing the same
// lifecycle/terminal transition rules as AddOrUpdateJob (see that function's
// doc comment). The run priority map is shorter (no waiting/queued).
func (db *DBWrapper) AddOrUpdateRun(ctx context.Context, workflowRun models.WorkflowRun, eventTimestamp time.Time) (bool, error) {
	incomingPrio, ok := models.RunStatusPriority(workflowRun.Status)
	if !ok {
		return false, nil
	}

	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to start transaction: %w", err)
	}

	var existingStatus string
	err = tx.QueryRow(`SELECT status FROM workflow_runs WHERE id = ?`, workflowRun.ID).
		Scan(&existingStatus)
	if err != nil && err != sql.ErrNoRows {
		_ = tx.Rollback()
		return false, fmt.Errorf("failed to load existing run status: %w", err)
	}

	if err == nil {
		existing := models.JobStatus(existingStatus)
		existingPrio, existingKnown := models.RunStatusPriority(existing)
		switch {
		case models.IsTerminalRunStatus(existing) && existing == workflowRun.Status:
			_ = tx.Rollback()
			return false, nil
		case models.IsTerminalRunStatus(existing):
			_ = tx.Rollback()
			return false, nil
		case existingKnown && incomingPrio < existingPrio:
			_ = tx.Rollback()
			return false, nil
		}
	}

	_, err = tx.Exec(
		`INSERT INTO workflow_runs (id, name, status, repository,
		html_url, display_title, conclusion, created_at, run_started_at, updated_at) 
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			status = excluded.status,
			repository = excluded.repository,
			html_url = excluded.html_url,
			display_title = excluded.display_title,
			conclusion = excluded.conclusion,
			created_at = excluded.created_at,
			run_started_at = excluded.run_started_at,
			updated_at = excluded.updated_at`,
		workflowRun.ID, string(workflowRun.Name), string(workflowRun.Status), string(workflowRun.RepositoryName),
		string(workflowRun.HtmlUrl), string(workflowRun.DisplayTitle), string(workflowRun.Conclusion),
		workflowRun.CreatedAt.Format(time.RFC3339), formatNullableTime(workflowRun.RunStartedAt), formatNullableTime(workflowRun.UpdatedAt),
	)

	if err != nil {
		_ = tx.Rollback()
		return false, fmt.Errorf("failed to execute upsert: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return true, nil
}

// GetWorkflowRunsPaginated retrieves workflow runs with pagination support.
// If repo is non-empty, results are filtered to that repository.
// If status is non-empty, results are filtered to that status/conclusion.
func (db *DBWrapper) GetWorkflowRunsPaginated(ctx context.Context, page int, limit int, repo string, status string) ([]models.WorkflowRun, int, error) {
	offset := (page - 1) * limit

	where := "WHERE 1=1"
	var args []interface{}
	if repo != "" {
		where += " AND repository = ?"
		args = append(args, repo)
	}
	if status != "" {
		switch status {
		case "requested", "in_progress", "completed":
			where += " AND status = ?"
			args = append(args, status)
		case "success", "failure", "cancelled", "action_required":
			where += " AND conclusion = ?"
			args = append(args, status)
		case "queued", "stale":
			// Job-level statuses: find runs that have at least one job with this status
			where += " AND EXISTS (SELECT 1 FROM workflow_jobs WHERE workflow_jobs.run_id = workflow_runs.id AND workflow_jobs.status = ?)"
			args = append(args, status)
		}
	}

	var totalCount int
	err := db.readDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM workflow_runs "+where, args...).Scan(&totalCount)
	if err != nil {
		if err == sql.ErrNoRows {
			return []models.WorkflowRun{}, 0, nil
		}
		return nil, 0, err
	}

	queryArgs := append(args, limit, offset)
	rows, err := db.readDB.QueryContext(ctx,
		"SELECT id, name, status, repository, html_url, display_title, conclusion, created_at, run_started_at, updated_at FROM workflow_runs "+where+" ORDER BY created_at DESC LIMIT ? OFFSET ?",
		queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var runs []models.WorkflowRun
	for rows.Next() {
		var run models.WorkflowRun
		var createdAt, startedAt, updatedAt sql.NullString
		if err := rows.Scan(&run.ID, &run.Name, &run.Status, &run.RepositoryName, &run.HtmlUrl, &run.DisplayTitle, &run.Conclusion, &createdAt, &startedAt, &updatedAt); err != nil {
			return nil, 0, err
		}
		run.CreatedAt = parseTime(createdAt.String)
		run.RunStartedAt = parseTime(startedAt.String)
		run.UpdatedAt = parseTime(updatedAt.String)
		runs = append(runs, run)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return runs, totalCount, nil
}

// GetRepositories returns the distinct list of repository names.
func (db *DBWrapper) GetRepositories(ctx context.Context) ([]string, error) {
	rows, err := db.readDB.QueryContext(ctx,
		"SELECT DISTINCT repository FROM workflow_runs WHERE repository != '' ORDER BY repository ASC")
	if err != nil {
		return nil, fmt.Errorf("failed to get repositories: %w", err)
	}
	defer rows.Close()

	var repos []string
	for rows.Next() {
		var repo string
		if err := rows.Scan(&repo); err != nil {
			return nil, fmt.Errorf("failed to scan repository: %w", err)
		}
		repos = append(repos, repo)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if repos == nil {
		repos = []string{}
	}
	return repos, nil
}

func (db *DBWrapper) GetWorkflowJobsByRunID(ctx context.Context, runID int64) ([]models.WorkflowJob, error) {
	rows, err := db.readDB.QueryContext(ctx, "SELECT id, name, run_id, status, labels, html_url, conclusion, created_at, started_at, completed_at FROM workflow_jobs WHERE run_id = ? ORDER BY created_at DESC", runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []models.WorkflowJob
	for rows.Next() {
		var job models.WorkflowJob
		var labelsJSON string
		var createdAt string
		var htmlUrl sql.NullString
		var startedAt, completedAt sql.NullString
		if err := rows.Scan(&job.ID, &job.Name, &job.RunID, &job.Status, &labelsJSON, &htmlUrl, &job.Conclusion, &createdAt, &startedAt, &completedAt); err != nil {
			return nil, err
		}
		job.Labels = labelsFromJSON(labelsJSON)
		job.HtmlUrl = htmlUrl.String
		job.CreatedAt = parseTime(createdAt)
		job.StartedAt = parseTime(startedAt.String)
		job.CompletedAt = parseTime(completedAt.String)
		jobs = append(jobs, job)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return jobs, nil
}

// GetWorkflowJobByID retrieves a single workflow job by its ID
func (db *DBWrapper) GetWorkflowJobByID(ctx context.Context, jobID int64) (models.WorkflowJob, error) {
	var job models.WorkflowJob
	var labelsJSON string
	var createdAt string
	var htmlUrl sql.NullString
	var startedAt, completedAt sql.NullString

	err := db.readDB.QueryRowContext(ctx, `
		SELECT id, name, run_id, status, labels, html_url, conclusion, 
			   created_at, started_at, completed_at 
		FROM workflow_jobs 
		WHERE id = ?`, jobID).Scan(
		&job.ID, &job.Name, &job.RunID, &job.Status,
		&labelsJSON, &htmlUrl, &job.Conclusion, &createdAt,
		&startedAt, &completedAt)

	if err != nil {
		if err == sql.ErrNoRows {
			return models.WorkflowJob{Status: ""}, nil
		}
		return models.WorkflowJob{}, err
	}

	job.Labels = labelsFromJSON(labelsJSON)
	job.HtmlUrl = htmlUrl.String
	job.CreatedAt = parseTime(createdAt)
	job.StartedAt = parseTime(startedAt.String)
	job.CompletedAt = parseTime(completedAt.String)

	return job, nil
}

// CleanupOldData removes workflow runs and jobs older than the retention period
func (db *DBWrapper) CleanupOldData(ctx context.Context, retentionPeriod time.Duration) (int64, int64, int64, error) {
	cutoff := time.Now().Add(-retentionPeriod)
	cutoffTime := cutoff.Format(time.RFC3339)

	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to start transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	jobResult, err := tx.Exec("DELETE FROM workflow_jobs WHERE created_at < ?", cutoffTime)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to delete old workflow jobs: %w", err)
	}

	deletedJobs, err := jobResult.RowsAffected()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to get affected jobs count: %w", err)
	}

	runResult, err := tx.Exec("DELETE FROM workflow_runs WHERE created_at < ?", cutoffTime)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to delete old workflow runs: %w", err)
	}

	deletedRuns, err := runResult.RowsAffected()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to get affected runs count: %w", err)
	}

	eventResult, err := tx.Exec("DELETE FROM webhook_events WHERE processed_at < ?", cutoffTime)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to delete old webhook events: %w", err)
	}

	deletedEvents, err := eventResult.RowsAffected()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("failed to get affected events count: %w", err)
	}

	// Expire whole check identities, never just their earlier evidence.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM check_run_observations
		WHERE (repository_id, check_run_id) IN (
			SELECT repository_id, check_run_id
			FROM check_run_observations
			GROUP BY repository_id, check_run_id
			HAVING MAX(received_at_ms) < ?
		)`, cutoff.UnixMilli()); err != nil {
		return 0, 0, 0, fmt.Errorf("failed to delete old check observations: %w", err)
	}

	// Expire complete commit/context streams, preserving the selected latest
	// publication whenever any observation in the stream is still retained.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM commit_status_observations
		WHERE (repository_id, commit_sha, context_key) IN (
			SELECT repository_id, commit_sha, context_key FROM commit_status_observations
			GROUP BY repository_id, commit_sha, context_key
			HAVING MAX(received_at_ms) < ?
		)`, cutoff.UnixMilli()); err != nil {
		return 0, 0, 0, fmt.Errorf("failed to delete old commit statuses: %w", err)
	}

	// Clean up old metrics snapshots
	if _, err := tx.Exec("DELETE FROM metrics_snapshots WHERE timestamp < ?", cutoffTime); err != nil {
		return 0, 0, 0, fmt.Errorf("failed to delete old metrics snapshots: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, 0, fmt.Errorf("failed to commit cleanup transaction: %w", err)
	}
	committed = true

	return deletedRuns, deletedJobs, deletedEvents, nil
}

// CleanupStaleJobs marks jobs stuck in 'queued' or 'in_progress' status
// for longer than the given threshold as 'stale'. This handles cases
// where webhook events were missed and jobs are left in a non-terminal state.
func (db *DBWrapper) CleanupStaleJobs(ctx context.Context, threshold time.Duration) (int64, error) {
	cutoffTime := time.Now().Add(-threshold).Format(time.RFC3339)

	result, err := db.writeDB.ExecContext(ctx, `
		UPDATE workflow_jobs
		SET status = 'stale', completed_at = CURRENT_TIMESTAMP
		WHERE status IN ('queued', 'in_progress')
		AND created_at < ?`, cutoffTime)
	if err != nil {
		return 0, fmt.Errorf("failed to mark stale jobs: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to get affected rows count: %w", err)
	}

	return affected, nil
}

func (db *DBWrapper) GetCurrentJobCounts(ctx context.Context) (int, int, error) {
	var running, queued int
	err := db.readDB.QueryRowContext(ctx, `
		SELECT 
			COALESCE(SUM(CASE WHEN status = 'in_progress' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'queued' THEN 1 ELSE 0 END), 0)
		FROM workflow_jobs
	`).Scan(&running, &queued)
	if err != nil {
		return 0, 0, err
	}
	return running, queued, nil
}

// formatNullableTime formats a time.Time as RFC3339 string, returning nil for zero times
func formatNullableTime(t time.Time) interface{} {
	if t.IsZero() {
		return nil
	}
	return t.Format(time.RFC3339)
}

// parseTime parses an RFC3339 string into time.Time, returning zero time on failure
func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		// Try other formats
		t, err = time.Parse("2006-01-02 15:04:05-07:00", s)
		if err != nil {
			t, err = time.Parse("2006-01-02T15:04:05Z", s)
			if err != nil {
				logger.Logger.Warn("Failed to parse time string", zap.String("input", s), zap.Error(err))
				return time.Time{}
			}
		}
	}
	return t
}
