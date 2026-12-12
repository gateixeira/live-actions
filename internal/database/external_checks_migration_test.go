package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/models"
	"github.com/gateixeira/live-actions/pkg/logger"
	"github.com/stretchr/testify/require"
)

func TestExternalChecksUpgradeExistingDatabase(t *testing.T) {
	logger.InitLogger("error")
	filename := filepath.Join(t.TempDir(), "upgrade.db")
	legacy, err := sql.Open("sqlite", filename)
	require.NoError(t, err)
	t.Cleanup(func() { _ = legacy.Close() })

	_, err = legacy.Exec(`CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)
	require.NoError(t, err)
	for i, path := range []string{
		"migrations/000001_create_initial_schema.up.sql",
		"migrations/000002_add_missing_indexes.up.sql",
	} {
		data, err := migrationsFS.ReadFile(path)
		require.NoError(t, err)
		_, err = legacy.Exec(string(data))
		require.NoError(t, err)
		_, err = legacy.Exec("INSERT INTO schema_migrations (version) VALUES (?)", i+1)
		require.NoError(t, err)
	}
	now := time.Now().UTC()
	_, err = legacy.Exec(`INSERT INTO workflow_runs (id, name, status, repository, created_at)
		VALUES (1, 'existing run', 'in_progress', 'owner/repo', ?)`, now.Format(time.RFC3339))
	require.NoError(t, err)
	_, err = legacy.Exec(`INSERT INTO workflow_jobs (id, name, run_id, status, created_at)
		VALUES (2, 'existing job', 1, 'in_progress', ?)`, now.Format(time.RFC3339))
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	w, r, err := InitDB(filename)
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	require.NoError(t, RunMigrations(w))

	var versions int
	require.NoError(t, r.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&versions))
	require.Equal(t, 4, versions)
	db := NewDBWrapper(w, r)
	ctx := context.Background()
	running, queued, err := db.GetCurrentJobCounts(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, running)
	require.Zero(t, queued)

	check := checkObservationEvent(12, 41, "created", "queued")
	inserted, err := db.StoreCheckRunObservation(ctx, check, "check", now)
	require.NoError(t, err)
	require.True(t, inserted)
	status := models.CommitStatusEvent{
		ID: 41, Repository: check.Repository, SHA: check.CheckRun.HeadSHA,
		Context: "ci/custom", State: "pending", CreatedAt: now,
	}
	inserted, err = db.StoreCommitStatusObservation(ctx, status, "status", now)
	require.NoError(t, err)
	require.True(t, inserted)
	checks, err := db.ListCheckRunStates(ctx, models.CheckRunFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, checks, 1)
	statuses, err := db.ListCommitStatusStates(ctx, models.CommitStatusFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, statuses, 1)

	_, _, _, err = db.CleanupOldData(ctx, 24*time.Hour)
	require.NoError(t, err)
	running, queued, err = db.GetCurrentJobCounts(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, running)
	require.Zero(t, queued)
}
