package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gateixeira/live-actions/models"
)

// StoreCheckRunObservation inserts an immutable typed observation. Redelivery
// of the same delivery for a repository/check identity is an idempotent no-op.
// Different deliveries are retained even when their contents match, because
// a delivery ID alone cannot establish an execution or lifecycle transition.
func (db *DBWrapper) StoreCheckRunObservation(ctx context.Context, event models.CheckRunEvent, deliveryID string, receivedAt time.Time) (bool, error) {
	if strings.TrimSpace(deliveryID) == "" || receivedAt.IsZero() {
		return false, fmt.Errorf("check observation requires delivery ID and receipt time")
	}
	snapshot, err := json.Marshal(event)
	if err != nil {
		return false, fmt.Errorf("encode check observation: %w", err)
	}
	if _, err := models.DecodeCheckRunEvent(snapshot); err != nil {
		return false, err
	}
	// Persist an exact, nullable UTC ordering key without changing the native snapshot.
	stamp := event.CheckRun.StartedAt
	if event.CheckRun.Status == "completed" {
		stamp = event.CheckRun.CompletedAt
	}
	var eventTime any
	if stamp != nil {
		eventTime = stamp.UTC().Format(nativeTimeLayout)
	}
	result, err := db.writeDB.ExecContext(ctx, `
		INSERT INTO check_run_observations
			(repository_id, check_run_id, delivery_id, received_at_ms, snapshot, event_time)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (repository_id, check_run_id, delivery_id) DO NOTHING`,
		event.Repository.ID, event.CheckRun.ID, deliveryID, receivedAt.UnixMilli(), string(snapshot), eventTime)
	if err != nil {
		return false, fmt.Errorf("store check observation: %w", err)
	}
	count, err := result.RowsAffected()
	return count > 0, err
}

// ListCheckRunObservations reads a bounded page of observations for one check
// in local insertion order. The order must not be used as GitHub event order.
func (db *DBWrapper) ListCheckRunObservations(ctx context.Context, repositoryID, checkRunID, afterID int64, limit int) ([]models.CheckRunObservation, error) {
	if repositoryID <= 0 || checkRunID <= 0 || afterID < 0 || limit <= 0 || limit > 1000 {
		return nil, fmt.Errorf("invalid check observation identity or pagination")
	}
	rows, err := db.readDB.QueryContext(ctx, `
		SELECT id, delivery_id, received_at_ms, snapshot
		FROM check_run_observations
		WHERE repository_id = ? AND check_run_id = ? AND id > ?
		ORDER BY id LIMIT ?`, repositoryID, checkRunID, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("query check observations: %w", err)
	}
	defer rows.Close()

	observations := make([]models.CheckRunObservation, 0)
	for rows.Next() {
		var observation models.CheckRunObservation
		var receivedAt int64
		var snapshot string
		if err := rows.Scan(&observation.ID, &observation.DeliveryID, &receivedAt, &snapshot); err != nil {
			return nil, fmt.Errorf("scan check observation: %w", err)
		}
		observation.ReceivedAt = time.UnixMilli(receivedAt).UTC()
		observation.Event, err = models.DecodeCheckRunEvent([]byte(snapshot))
		if err != nil {
			return nil, fmt.Errorf("decode stored check observation: %w", err)
		}
		observations = append(observations, observation)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return observations, nil
}
