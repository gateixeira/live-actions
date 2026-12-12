package database

import (
	"context"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/models"
	"github.com/stretchr/testify/require"
)

func checkObservationEvent(repositoryID, checkID int64, action, status string) models.CheckRunEvent {
	return models.CheckRunEvent{
		Action: action,
		Repository: models.CheckRepository{
			ID: repositoryID, FullName: "owner/repo",
		},
		CheckRun: models.CheckRun{
			ID: checkID, Name: "Quality Gate",
			HeadSHA: "0123456789012345678901234567890123456789",
			Status:  status,
		},
	}
}

func TestCheckRunObservationsPreserveOutOfOrderEvidence(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	receivedAt := time.Date(2026, 12, 11, 12, 2, 0, 0, time.UTC)
	started := receivedAt.Add(-2 * time.Minute)
	completed := receivedAt.Add(-time.Minute)
	done := checkObservationEvent(12, 41, "completed", "completed")
	done.CheckRun.Conclusion = "success"
	done.CheckRun.StartedAt = &started
	done.CheckRun.CompletedAt = &completed
	created := checkObservationEvent(12, 41, "created", "queued")

	inserted, err := db.StoreCheckRunObservation(ctx, done, "delivery-completed", receivedAt)
	require.NoError(t, err)
	require.True(t, inserted)

	inserted, err = db.StoreCheckRunObservation(ctx, created, "delivery-created", receivedAt.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, inserted)

	// A retry cannot replace the first observation or change receipt time.
	inserted, err = db.StoreCheckRunObservation(ctx, done, "delivery-completed", receivedAt.Add(time.Hour))
	require.NoError(t, err)
	require.False(t, inserted)

	first, err := db.ListCheckRunObservations(ctx, 12, 41, 0, 1)
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.Equal(t, done, first[0].Event)
	require.Equal(t, receivedAt, first[0].ReceivedAt)

	second, err := db.ListCheckRunObservations(ctx, 12, 41, first[0].ID, 1)
	require.NoError(t, err)
	require.Len(t, second, 1)
	require.Equal(t, created, second[0].Event)
	require.Nil(t, second[0].Event.CheckRun.StartedAt)
	require.Nil(t, second[0].Event.CheckRun.App)

	end, err := db.ListCheckRunObservations(ctx, 12, 41, second[0].ID, 1)
	require.NoError(t, err)
	require.Empty(t, end)
}

func TestCheckRunObservationsKeepDistinctIdentities(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	receivedAt := time.Now().UTC()
	for _, pair := range [][2]int64{{12, 41}, {12, 42}, {13, 41}} {
		event := checkObservationEvent(pair[0], pair[1], "created", "queued")
		inserted, err := db.StoreCheckRunObservation(ctx, event, "delivery-a", receivedAt)
		require.NoError(t, err)
		require.True(t, inserted)
		inserted, err = db.StoreCheckRunObservation(ctx, event, "delivery-b", receivedAt)
		require.NoError(t, err)
		require.True(t, inserted)
	}
	for _, pair := range [][2]int64{{12, 41}, {12, 42}, {13, 41}} {
		observations, err := db.ListCheckRunObservations(ctx, pair[0], pair[1], 0, 10)
		require.NoError(t, err)
		require.Len(t, observations, 2)
		for _, observation := range observations {
			require.Equal(t, pair[0], observation.Event.Repository.ID)
			require.Equal(t, pair[1], observation.Event.CheckRun.ID)
		}
	}
	running, queued, err := db.GetCurrentJobCounts(ctx)
	require.NoError(t, err)
	require.Zero(t, running)
	require.Zero(t, queued)
}

func TestCheckRunObservationsRejectInvalidInput(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	event := checkObservationEvent(12, 41, "created", "queued")
	for _, deliveryID := range []string{"", " "} {
		inserted, err := db.StoreCheckRunObservation(ctx, event, deliveryID, time.Now())
		require.Error(t, err)
		require.False(t, inserted)
	}
	_, err := db.StoreCheckRunObservation(ctx, event, "delivery", time.Time{})
	require.Error(t, err)
	event.CheckRun.ID = 0
	_, err = db.StoreCheckRunObservation(ctx, event, "delivery", time.Now())
	require.Error(t, err)

	for _, limit := range []int{-1, 0, 1001} {
		_, err := db.ListCheckRunObservations(ctx, 12, 41, 0, limit)
		require.Error(t, err)
	}
	_, err = db.ListCheckRunObservations(ctx, 12, 41, -1, 10)
	require.Error(t, err)
}
