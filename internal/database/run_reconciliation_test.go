package database

import (
	"context"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/models"
	"github.com/stretchr/testify/require"
)

func TestRunReconciliationCompareAndSet(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-2 * time.Hour)
	run := newRun(41, models.JobStatusInProgress)
	run.CreatedAt, run.UpdatedAt = old, old
	run.HtmlUrl = "https://github.com/owner/repo/actions/runs/41"
	_, err := db.AddOrUpdateRun(ctx, run, old)
	require.NoError(t, err)
	fresh := newRun(42, models.JobStatusInProgress)
	fresh.UpdatedAt = now
	_, err = db.AddOrUpdateRun(ctx, fresh, now)
	require.NoError(t, err)

	candidates, err := db.ListRunReconciliationCandidates(ctx, now.Add(-time.Hour), 0, 42, 20)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.EqualValues(t, 41, candidates[0].ID)

	changed, err := db.CompleteReconciledRun(ctx, candidates[0], "failure", old.Add(-time.Minute), time.Time{})
	require.NoError(t, err)
	require.False(t, changed)

	// An intervening webhook update invalidates the snapshot.
	run.UpdatedAt = old.Add(time.Minute)
	_, err = db.AddOrUpdateRun(ctx, run, run.UpdatedAt)
	require.NoError(t, err)
	changed, err = db.CompleteReconciledRun(ctx, candidates[0], "failure", now, time.Time{})
	require.NoError(t, err)
	require.False(t, changed)

	candidates, err = db.ListRunReconciliationCandidates(ctx, now.Add(-time.Hour), 0, 42, 20)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	changed, err = db.CompleteReconciledRun(ctx, candidates[0], "failure", now, time.Time{})
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = db.CompleteReconciledRun(ctx, candidates[0], "success", now, time.Time{})
	require.NoError(t, err)
	require.False(t, changed)

	// Older webhook deliveries cannot reopen an authoritative completion.
	changed, err = db.AddOrUpdateRun(ctx, run, old)
	require.NoError(t, err)
	require.False(t, changed)
	runs, _, err := db.GetWorkflowRunsPaginated(ctx, 1, 20, "", "completed")
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, "failure", runs[0].Conclusion)
}

func TestRunReconciliationPersistsAuthoritativeStart(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-2 * time.Hour)
	for _, tc := range []struct {
		name      string
		status    models.JobStatus
		existing  time.Time
		confirmed time.Time
		want      time.Time
	}{
		{"missing start webhook", models.JobStatusRequested, time.Time{}, old.Add(time.Minute), old.Add(time.Minute)},
		{"correct existing start", models.JobStatusInProgress, old, old.Add(time.Minute), old.Add(time.Minute)},
		{"preserve existing start", models.JobStatusInProgress, old, time.Time{}, old},
		{"preserve missing start", models.JobStatusRequested, time.Time{}, time.Time{}, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			ctx := context.Background()
			run := newRun(41, tc.status)
			run.CreatedAt, run.UpdatedAt, run.RunStartedAt = old, old, tc.existing
			run.HtmlUrl = "https://github.com/owner/repo/actions/runs/41"
			_, err := db.AddOrUpdateRun(ctx, run, old)
			require.NoError(t, err)

			candidates, err := db.ListRunReconciliationCandidates(ctx, now.Add(-time.Hour), 0, 42, 20)
			require.NoError(t, err)
			require.Len(t, candidates, 1)
			changed, err := db.CompleteReconciledRun(ctx, candidates[0], "success", now, tc.confirmed)
			require.NoError(t, err)
			require.True(t, changed)

			runs, _, err := db.GetWorkflowRunsPaginated(ctx, 1, 20, "", "completed")
			require.NoError(t, err)
			require.Len(t, runs, 1)
			require.True(t, tc.want.Equal(runs[0].RunStartedAt), "expected start %v, got %v", tc.want, runs[0].RunStartedAt)
			require.Equal(t, "success", runs[0].Conclusion)
		})
	}
}

func TestRunReconciliationScanBound(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-2 * time.Hour)
	add := func(id int64) {
		run := newRun(id, models.JobStatusInProgress)
		run.CreatedAt, run.UpdatedAt = old, old
		_, err := db.AddOrUpdateRun(ctx, run, old)
		require.NoError(t, err)
	}

	upperID, err := db.RunReconciliationUpperID(ctx)
	require.NoError(t, err)
	require.Zero(t, upperID)
	add(41)
	add(42)
	upperID, err = db.RunReconciliationUpperID(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 42, upperID)
	add(43)

	candidates, err := db.ListRunReconciliationCandidates(ctx, now.Add(-time.Hour), 0, upperID, 1)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.EqualValues(t, 41, candidates[0].ID)
	candidates, err = db.ListRunReconciliationCandidates(ctx, now.Add(-time.Hour), 41, upperID, 20)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.EqualValues(t, 42, candidates[0].ID)
	candidates, err = db.ListRunReconciliationCandidates(ctx, now.Add(-time.Hour), 42, upperID, 20)
	require.NoError(t, err)
	require.Empty(t, candidates)

	upperID, err = db.RunReconciliationUpperID(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 43, upperID)
	candidates, err = db.ListRunReconciliationCandidates(ctx, now.Add(-time.Hour), 42, upperID, 20)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.EqualValues(t, 43, candidates[0].ID)
}
