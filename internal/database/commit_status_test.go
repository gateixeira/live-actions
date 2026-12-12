package database

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/models"
	"github.com/stretchr/testify/require"
)

func TestCommitStatusProjectionAndRetention(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-48 * time.Hour)
	event := models.CommitStatusEvent{
		ID: 41, Repository: models.CheckRepository{ID: 12, FullName: "owner/status-only"},
		SHA: "0123456789012345678901234567890123456789", Context: "CI/quality",
		State: "pending", CreatedAt: old,
	}
	// A newer native success arrives first, then a delayed pending.
	done := event
	done.ID, done.State, done.CreatedAt = 42, "success", old.Add(time.Minute)
	inserted, err := db.StoreCommitStatusObservation(ctx, done, "done", old)
	require.NoError(t, err)
	require.True(t, inserted)
	inserted, err = db.StoreCommitStatusObservation(ctx, event, "late", now)
	require.NoError(t, err)
	require.True(t, inserted)
	inserted, err = db.StoreCommitStatusObservation(ctx, done, "redelivery", now)
	require.NoError(t, err)
	require.False(t, inserted)
	filter := models.CommitStatusFilter{Context: "ci/QUALITY", Limit: 10}
	states, err := db.ListCommitStatusStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, int64(42), states[0].Event.ID)
	require.Equal(t, "success", states[0].Event.State)
	filter.State = "pending"
	states, err = db.ListCommitStatusStates(ctx, filter)
	require.NoError(t, err)
	require.Empty(t, states)

	// Same context with a later publication may restart at pending.
	event.ID, event.CreatedAt = 43, done.CreatedAt.Add(time.Nanosecond)
	inserted, err = db.StoreCommitStatusObservation(ctx, event, "restart", now)
	require.NoError(t, err)
	require.True(t, inserted)
	states, err = db.ListCommitStatusStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, int64(43), states[0].Event.ID)

	// Other context is independent and expires as a whole.
	event.ID, event.Context = 44, "ci/other"
	_, err = db.StoreCommitStatusObservation(ctx, event, "old-other", old)
	require.NoError(t, err)
	_, _, _, err = db.CleanupOldData(ctx, 24*time.Hour)
	require.NoError(t, err)
	states, err = db.ListCommitStatusStates(ctx, models.CommitStatusFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, int64(43), states[0].Event.ID)
	options, err := db.GetCheckRunOptions(ctx)
	require.NoError(t, err)
	require.Contains(t, options.Repositories, models.CheckRunOption{ID: 12, Label: "owner/status-only"})
	require.Empty(t, options.Providers)
	running, queued, err := db.GetCurrentJobCounts(ctx)
	require.NoError(t, err)
	require.Zero(t, running)
	require.Zero(t, queued)
}

func TestCommitStatusKeysetUsesStreamAnchorAndLatestPublication(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	event := models.CommitStatusEvent{
		Repository: models.CheckRepository{ID: 12, FullName: "owner/status"},
		SHA:        "0123456789012345678901234567890123456789", CreatedAt: now,
		State: "pending", Context: "CI/first", ID: 41,
	}
	_, err := db.StoreCommitStatusObservation(ctx, event, "first", now)
	require.NoError(t, err)
	event.ID, event.Context = 42, "ci/second"
	_, err = db.StoreCommitStatusObservation(ctx, event, "second", now)
	require.NoError(t, err)
	event.ID, event.Context, event.State = 43, "ci/FIRST", "success"
	_, err = db.StoreCommitStatusObservation(ctx, event, "first-tie", now.Add(time.Minute))
	require.NoError(t, err)

	filter := models.CommitStatusFilter{RepositoryID: 12, Limit: 1}
	firstPage, err := db.ListCommitStatusStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, firstPage, 1)
	require.Equal(t, int64(42), firstPage[0].Event.ID)

	filter.BeforeID = firstPage[0].FirstObservationID
	secondPage, err := db.ListCommitStatusStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, secondPage, 1)
	require.Equal(t, int64(43), secondPage[0].Event.ID)
	require.Less(t, secondPage[0].FirstObservationID, firstPage[0].FirstObservationID)
	require.Equal(t, now.Add(time.Minute), secondPage[0].LastReceivedAt)

	filter.BeforeID = 0
	filter.State = "pending"
	pending, err := db.ListCommitStatusStates(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, firstPage, pending)
	filter.Context = "CI/FIRST"
	pending, err = db.ListCommitStatusStates(ctx, filter)
	require.NoError(t, err)
	require.Empty(t, pending)
	filter.State = "success"
	success, err := db.ListCommitStatusStates(ctx, filter)
	require.NoError(t, err)
	require.Equal(t, secondPage, success)
}

func TestCommitStatusUnicodeContextFilter(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for i, name := range []string{strings.Repeat("界", 200), strings.Repeat("😀", models.CommitStatusContextFilterLimit)} {
		event := models.CommitStatusEvent{
			ID: int64(i + 1), Repository: models.CheckRepository{ID: 12, FullName: "owner/repo"},
			SHA: "0123456789012345678901234567890123456789", Context: name,
			State: "success", CreatedAt: now,
		}
		_, err := db.StoreCommitStatusObservation(ctx, event, "unicode", now)
		require.NoError(t, err)
		states, err := db.ListCommitStatusStates(ctx, models.CommitStatusFilter{Context: name, Limit: 10})
		require.NoError(t, err)
		require.Len(t, states, 1)
		require.Equal(t, name, states[0].Event.Context)
	}
	_, err := db.ListCommitStatusStates(ctx, models.CommitStatusFilter{
		Context: strings.Repeat("界", models.CommitStatusContextFilterLimit+1), Limit: 10,
	})
	require.Error(t, err)
}
