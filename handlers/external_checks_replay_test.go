package handlers

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/internal/database"
	"github.com/gateixeira/live-actions/internal/services"
	"github.com/gateixeira/live-actions/models"
	"github.com/stretchr/testify/require"
)

func TestExternalChecksTransientReplayRemainsPending(t *testing.T) {
	_, _ = setupWebhookTest()
	w, r, err := database.InitDB(filepath.Join(t.TempDir(), "replay.db"))
	require.NoError(t, err)
	defer w.Close()
	defer r.Close()
	db := database.NewDBWrapper(w, r)
	store := &checkStoreStub{err: context.DeadlineExceeded}
	handler := NewCheckRunHandler(store)
	handler.notify = func() {}
	h := &WebhookHandler{db: db, handlers: map[string]EventHandler{"check_run": handler}}
	ctx := context.Background()
	receipt := time.Now().Add(-time.Hour).Truncate(time.Second).Add(900 * time.Millisecond)
	event := &models.OrderedEvent{
		Sequence: models.EventSequence{
			DeliveryID: "retry", ReceivedAt: receipt, Timestamp: receipt,
		},
		EventType: "check_run", RawPayload: []byte(checkRunCreatedPayload),
		OrderingKey: "check_run_12_41",
	}
	require.NoError(t, db.StoreWebhookEvent(ctx, event))
	events, err := db.GetPendingEventsGrouped(ctx, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.ErrorIs(t, h.processOrderedEvent(events[0]), context.DeadlineExceeded)
	events, err = db.GetPendingEventsGrouped(ctx, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.True(t, receipt.Equal(events[0].Sequence.ReceivedAt))

	store.err = nil
	store.inserted = true
	require.NoError(t, h.processOrderedEvent(events[0]))
	events, err = db.GetPendingEventsGrouped(ctx, 10)
	require.NoError(t, err)
	require.Empty(t, events)

	event.Sequence.DeliveryID = "permanent"
	event.RawPayload = []byte("{}")
	require.NoError(t, db.StoreWebhookEvent(ctx, event))
	events, err = db.GetPendingEventsGrouped(ctx, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.ErrorIs(t, h.processOrderedEvent(events[0]), services.ErrPermanent)
	events, err = db.GetPendingEventsGrouped(ctx, 10)
	require.NoError(t, err)
	require.Empty(t, events)
}
