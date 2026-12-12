package database

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/models"
	"github.com/stretchr/testify/require"
)

func TestGetCheckRunOptionsUsesStableIdentities(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, id := range []int64{88, 99} {
		event := checkObservationEvent(12, id, "created", "queued")
		event.CheckRun.App = &models.CheckApp{ID: id, Name: "Same label"}
		_, err := db.StoreCheckRunObservation(ctx, event, "created", now)
		require.NoError(t, err)
	}
	event := checkObservationEvent(13, 1, "created", "queued")
	event.Repository.FullName = "other/repo"
	_, err := db.StoreCheckRunObservation(ctx, event, "unknown", now)
	require.NoError(t, err)
	options, err := db.GetCheckRunOptions(ctx)
	require.NoError(t, err)
	require.Len(t, options.Repositories, 2)
	require.Len(t, options.Providers, 3)
	require.Contains(t, options.Providers, models.CheckRunOption{ID: 88, Label: "Same label"})
	require.Contains(t, options.Providers, models.CheckRunOption{ID: 99, Label: "Same label"})
	require.Contains(t, options.Providers, models.CheckRunOption{ID: -1, Label: "Unidentified provider"})
	require.False(t, options.Truncated)
}

func TestCheckRunOptionsCacheExpiryAndIsolation(t *testing.T) {
	db := newTestDB(t).(*DBWrapper)
	ctx := context.Background()
	now := time.Now().UTC()
	event := checkObservationEvent(12, 41, "created", "queued")
	_, err := db.StoreCheckRunObservation(ctx, event, "first", now)
	require.NoError(t, err)
	first, err := db.GetCheckRunOptions(ctx)
	require.NoError(t, err)
	require.Len(t, first.Repositories, 1)
	original := first.Repositories[0]
	first.Repositories[0].Label = "caller mutation"

	event.Repository.ID = 13
	event.Repository.FullName = "new/repo"
	_, err = db.StoreCheckRunObservation(ctx, event, "second", now)
	require.NoError(t, err)
	cached, err := db.GetCheckRunOptions(ctx)
	require.NoError(t, err)
	require.Equal(t, []models.CheckRunOption{original}, cached.Repositories)

	db.checkOptions.mu.Lock()
	db.checkOptions.expires = time.Time{}
	db.checkOptions.mu.Unlock()
	fresh, err := db.GetCheckRunOptions(ctx)
	require.NoError(t, err)
	require.Len(t, fresh.Repositories, 2)
}

func TestCheckRunOptionsCacheSharesFlightAndDoesNotCacheFailures(t *testing.T) {
	var cache checkOptionsCache
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	load := func(ctx context.Context) (models.CheckRunOptions, error) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
			return models.CheckRunOptions{Repositories: []models.CheckRunOption{{ID: 12, Label: "owner/repo"}}}, nil
		case <-ctx.Done():
			return models.CheckRunOptions{}, ctx.Err()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, err := cache.get(ctx, load)
		first <- err
	}()
	<-started
	cancel()
	require.ErrorIs(t, <-first, context.Canceled)

	// The abandoned caller's query remains shared, rather than being cancelled.
	second := make(chan error, 1)
	go func() {
		_, err := cache.get(context.Background(), load)
		second <- err
	}()
	close(release)
	require.NoError(t, <-second)
	require.Equal(t, int32(1), calls.Load())

	cache.mu.Lock()
	cache.expires = time.Time{}
	cache.mu.Unlock()
	failure := errors.New("temporary discovery failure")
	_, err := cache.get(context.Background(), func(context.Context) (models.CheckRunOptions, error) {
		return models.CheckRunOptions{}, failure
	})
	require.ErrorIs(t, err, failure)
	value, err := cache.get(context.Background(), func(context.Context) (models.CheckRunOptions, error) {
		return models.CheckRunOptions{Repositories: []models.CheckRunOption{{ID: 13}}}, nil
	})
	require.NoError(t, err)
	require.Equal(t, int64(13), value.Repositories[0].ID)
}
