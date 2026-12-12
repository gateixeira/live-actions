package database

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/models"
	"github.com/stretchr/testify/require"
)

func TestCheckRunStateUsesNativeTimeRatherThanReceiptOrder(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	started := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	completed := started.Add(time.Minute)
	done := checkObservationEvent(12, 41, "completed", "completed")
	done.CheckRun.StartedAt = &started
	done.CheckRun.CompletedAt = &completed
	done.CheckRun.Conclusion = "success"
	created := checkObservationEvent(12, 41, "created", "in_progress")
	created.CheckRun.StartedAt = &started

	_, err := db.StoreCheckRunObservation(ctx, done, "completed", completed)
	require.NoError(t, err)
	_, err = db.StoreCheckRunObservation(ctx, created, "late-created", completed.Add(time.Minute))
	require.NoError(t, err)

	state, err := db.GetCheckRunState(ctx, 12, 41)
	require.NoError(t, err)
	require.Equal(t, "completed", state.Observation.Event.CheckRun.Status)
	require.Equal(t, "success", state.Observation.Event.CheckRun.Conclusion)
	require.Equal(t, completed.Add(time.Minute), state.LastReceivedAt)
	require.False(t, state.OrderingUncertain)

	// A later native start may indicate same-ID reuse. Do not permanently
	// pin the check to a terminal state as the workflow-run logic does.
	reopenedAt := completed.Add(2 * time.Minute)
	created.CheckRun.StartedAt = &reopenedAt
	_, err = db.StoreCheckRunObservation(ctx, created, "reopened", reopenedAt)
	require.NoError(t, err)
	state, err = db.GetCheckRunState(ctx, 12, 41)
	require.NoError(t, err)
	require.Equal(t, "in_progress", state.Observation.Event.CheckRun.Status)
	require.False(t, state.OrderingUncertain)
}

func TestCheckRunStateReportsUncertainOrdering(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	done := checkObservationEvent(12, 41, "completed", "completed")
	done.CheckRun.CompletedAt = &now
	done.CheckRun.Conclusion = "success"
	queued := checkObservationEvent(12, 41, "created", "queued")
	_, err := db.StoreCheckRunObservation(ctx, done, "done", now)
	require.NoError(t, err)
	_, err = db.StoreCheckRunObservation(ctx, queued, "queued", now.Add(time.Minute))
	require.NoError(t, err)

	state, err := db.GetCheckRunState(ctx, 12, 41)
	require.NoError(t, err)
	require.Equal(t, "completed", state.Observation.Event.CheckRun.Status)
	require.True(t, state.OrderingUncertain)

	_, err = db.GetCheckRunState(ctx, 13, 41)
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestCheckRunStateWithoutTimestampsIsDeterministic(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	created := checkObservationEvent(12, 41, "created", "queued")
	done := checkObservationEvent(12, 41, "completed", "completed")
	done.CheckRun.Conclusion = "neutral"
	_, err := db.StoreCheckRunObservation(ctx, done, "a", now)
	require.NoError(t, err)
	_, err = db.StoreCheckRunObservation(ctx, created, "z", now.Add(time.Minute))
	require.NoError(t, err)
	state, err := db.GetCheckRunState(ctx, 12, 41)
	require.NoError(t, err)
	require.Equal(t, "completed", state.Observation.Event.CheckRun.Status)
	require.True(t, state.OrderingUncertain)
	require.Nil(t, state.Observation.Event.CheckRun.CompletedAt)
}

func TestCheckRunRetentionPreservesWholeRecentIdentities(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-48 * time.Hour)
	for _, id := range []int64{41, 42} {
		event := checkObservationEvent(12, id, "completed", "completed")
		event.CheckRun.CompletedAt = &old
		event.CheckRun.Conclusion = "success"
		_, err := db.StoreCheckRunObservation(ctx, event, "old", old)
		require.NoError(t, err)
	}
	// A delayed creation of a recently observed identity must not cause
	// cleanup to remove the only completion evidence.
	created := checkObservationEvent(12, 42, "created", "queued")
	_, err := db.StoreCheckRunObservation(ctx, created, "recent", now)
	require.NoError(t, err)
	_, _, _, err = db.CleanupOldData(ctx, 24*time.Hour)
	require.NoError(t, err)

	_, err = db.GetCheckRunState(ctx, 12, 41)
	require.ErrorIs(t, err, sql.ErrNoRows)
	state, err := db.GetCheckRunState(ctx, 12, 42)
	require.NoError(t, err)
	require.Equal(t, "completed", state.Observation.Event.CheckRun.Status)
	history, err := db.ListCheckRunObservations(ctx, 12, 42, 0, 10)
	require.NoError(t, err)
	require.Len(t, history, 2)
}

func TestCheckRunStatePreciseTimestampOrdering(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	earlier := time.Date(2026, 12, 11, 12, 0, 0, 100100000, time.UTC)
	later := earlier.Add(100 * time.Microsecond)
	for _, tc := range []struct {
		name      string
		id        int64
		second    time.Time
		uncertain bool
	}{
		{"distinct sub-millisecond times", 41, later.In(time.FixedZone("offset", 9*3600)), false},
		{"equal instant across offsets", 42, earlier.In(time.FixedZone("offset", 9*3600)), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			done := checkObservationEvent(12, tc.id, "completed", "completed")
			done.CheckRun.CompletedAt = &earlier
			done.CheckRun.Conclusion = "success"
			_, err := db.StoreCheckRunObservation(ctx, done, "z", earlier)
			require.NoError(t, err)
			done.CheckRun.CompletedAt = &tc.second
			done.CheckRun.Conclusion = "failure"
			_, err = db.StoreCheckRunObservation(ctx, done, "a", later)
			require.NoError(t, err)
			state, err := db.GetCheckRunState(ctx, 12, tc.id)
			require.NoError(t, err)
			require.Equal(t, tc.uncertain, state.OrderingUncertain)
			if tc.uncertain {
				require.Equal(t, "success", state.Observation.Event.CheckRun.Conclusion)
			} else {
				require.Equal(t, "failure", state.Observation.Event.CheckRun.Conclusion)
			}
			states, err := db.ListCheckRunStates(ctx, models.CheckRunFilter{Limit: 10})
			require.NoError(t, err)
			require.Contains(t, states, state)
		})
	}
}

func TestCheckRunStateRetainsHistoricalConflicts(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	later := now.Add(time.Minute)
	for _, tc := range []struct {
		id        int64
		firstTime *time.Time
		conflict  bool
	}{
		{41, &now, true},
		{42, nil, true},
		{43, &now, false},
	} {
		event := checkObservationEvent(12, tc.id, "completed", "completed")
		event.CheckRun.CompletedAt = tc.firstTime
		event.CheckRun.Conclusion = "success"
		_, err := db.StoreCheckRunObservation(ctx, event, "a", now)
		require.NoError(t, err)

		event.CheckRun.CompletedAt = &now
		if tc.conflict {
			event.CheckRun.Conclusion = "failure"
		}
		_, err = db.StoreCheckRunObservation(ctx, event, "b", now)
		require.NoError(t, err)

		event.CheckRun.CompletedAt = &later
		event.CheckRun.Conclusion = "success"
		_, err = db.StoreCheckRunObservation(ctx, event, "c", later)
		require.NoError(t, err)

		state, err := db.GetCheckRunState(ctx, 12, tc.id)
		require.NoError(t, err)
		require.Equal(t, "c", state.Observation.DeliveryID)
		require.Equal(t, tc.conflict, state.OrderingUncertain)
		states, err := db.ListCheckRunStates(ctx, models.CheckRunFilter{RepositoryID: 12, Limit: 10})
		require.NoError(t, err)
		require.Contains(t, states, state)
	}
}
