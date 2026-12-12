package database

import (
	"context"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/models"
	"github.com/stretchr/testify/require"
)

func TestExternalChecksSpillPreservesReceiptTime(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	receipt := time.Now().Add(-time.Hour).Truncate(time.Second).Add(900123456 * time.Nanosecond)
	for _, delivery := range []string{"single", "batch"} {
		event := &models.OrderedEvent{
			Sequence: models.EventSequence{
				DeliveryID: delivery, Timestamp: receipt, ReceivedAt: receipt,
			},
			EventType: "check_run", RawPayload: []byte("{}"), OrderingKey: "check_run_12_41",
		}
		if delivery == "single" {
			require.NoError(t, db.StoreWebhookEvent(ctx, event))
		} else {
			require.NoError(t, db.StoreWebhookEvents(ctx, []*models.OrderedEvent{event}))
		}
	}
	for _, read := range []func() ([]*models.OrderedEvent, error){
		func() ([]*models.OrderedEvent, error) { return db.GetPendingEventsGrouped(ctx, 10) },
		func() ([]*models.OrderedEvent, error) { return db.GetPendingEventsByAge(ctx, time.Minute, 10) },
	} {
		events, err := read()
		require.NoError(t, err)
		require.Len(t, events, 2)
		for _, event := range events {
			require.True(t, receipt.Equal(event.Sequence.ReceivedAt))
		}
	}
}
