package database

import (
	"context"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/models"
	"github.com/stretchr/testify/require"
)

func TestListCheckRunStatesFiltersAfterProjection(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, id := range []int64{41, 42, 43} {
		event := checkObservationEvent(12, id, "created", "queued")
		if id != 43 {
			event.CheckRun.App = &models.CheckApp{ID: 88, Slug: "arbitrary-provider"}
		}
		_, err := db.StoreCheckRunObservation(ctx, event, "created", now)
		require.NoError(t, err)
	}
	done := checkObservationEvent(12, 41, "completed", "completed")
	done.CheckRun.App = &models.CheckApp{ID: 88}
	done.CheckRun.CompletedAt = &now
	done.CheckRun.Conclusion = "success"
	_, err := db.StoreCheckRunObservation(ctx, done, "completed", now)
	require.NoError(t, err)

	filter := models.CheckRunFilter{RepositoryID: 12, AppID: 88, Status: "queued", Limit: 10}
	states, err := db.ListCheckRunStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, int64(42), states[0].Observation.Event.CheckRun.ID)

	filter.AppID = -1
	states, err = db.ListCheckRunStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, int64(43), states[0].Observation.Event.CheckRun.ID)

	filter.AppID, filter.Status, filter.Limit = 0, "", 2
	states, err = db.ListCheckRunStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, states, 2)
	require.Equal(t, int64(43), states[0].Observation.Event.CheckRun.ID)
	require.Equal(t, int64(42), states[1].Observation.Event.CheckRun.ID)
	filter.BeforeID = states[1].FirstObservationID
	states, err = db.ListCheckRunStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, int64(41), states[0].Observation.Event.CheckRun.ID)
	detail, err := db.GetCheckRunState(ctx, 12, 41)
	require.NoError(t, err)
	require.Equal(t, detail, states[0])

	filter.RepositoryID, filter.BeforeID = 99, 0
	states, err = db.ListCheckRunStates(ctx, filter)
	require.NoError(t, err)
	require.Empty(t, states)
}

func TestListCheckRunStatesExcludesOnlyNativeActionsMetadata(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, tc := range []struct {
		id    int64
		slug  string
		owner string
	}{
		{41, "github-actions", "github"},
		{42, "github-actions", "other-owner"},
		{43, "arbitrary-app", "github"},
		{44, "", ""},
	} {
		event := checkObservationEvent(12, tc.id, "created", "queued")
		event.CheckRun.Name = "Same check name"
		if tc.slug != "" {
			event.CheckRun.App = &models.CheckApp{ID: tc.id, Slug: tc.slug}
			event.CheckRun.App.Owner = &struct {
				Login string `json:"login"`
			}{Login: tc.owner}
		}
		_, err := db.StoreCheckRunObservation(ctx, event, "created", now)
		require.NoError(t, err)
	}
	filter := models.CheckRunFilter{Limit: 10, ExcludeNativeActions: true}
	states, err := db.ListCheckRunStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, states, 3)
	for _, state := range states {
		require.NotEqual(t, int64(41), state.Observation.Event.CheckRun.ID)
	}
	filter.ExcludeNativeActions = false
	states, err = db.ListCheckRunStates(ctx, filter)
	require.NoError(t, err)
	require.Len(t, states, 4)
}
