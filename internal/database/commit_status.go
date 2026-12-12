package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gateixeira/live-actions/models"
)

// StoreCommitStatusObservation retains each distinct publication once.
// Status IDs identify immutable publications, even across redeliveries
// with different delivery IDs. Receipt time never determines publication order.
func (db *DBWrapper) StoreCommitStatusObservation(ctx context.Context, event models.CommitStatusEvent, deliveryID string, receivedAt time.Time) (bool, error) {
	if strings.TrimSpace(deliveryID) == "" || receivedAt.IsZero() {
		return false, fmt.Errorf("status observation requires delivery ID and receipt time")
	}
	snapshot, err := json.Marshal(event)
	if err != nil {
		return false, err
	}
	event, err = models.DecodeCommitStatusEvent(snapshot)
	if err != nil {
		return false, err
	}
	snapshot, err = json.Marshal(event)
	if err != nil {
		return false, err
	}
	// Fixed-width UTC timestamps retain fractional precision and sort
	// chronologically without relying on local time zones or SQLite floats.
	createdAt := event.CreatedAt.UTC().Format(nativeTimeLayout)
	result, err := db.writeDB.ExecContext(ctx, `
		INSERT INTO commit_status_observations
			(repository_id, status_id, commit_sha, context_key, delivery_id, created_at, received_at_ms, snapshot)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (repository_id, status_id) DO NOTHING`,
		event.Repository.ID, event.ID, event.SHA, strings.ToLower(event.Context), deliveryID,
		createdAt, receivedAt.UnixMilli(), string(snapshot))
	if err != nil {
		return false, fmt.Errorf("store status observation: %w", err)
	}
	count, err := result.RowsAffected()
	return count > 0, err
}

// ListCommitStatusStates returns the latest publication per repository,
// commit and case-insensitive context, using creation time and status ID.
// The stable first-observation cursor is independent of publication time.
func (db *DBWrapper) ListCommitStatusStates(ctx context.Context, filter models.CommitStatusFilter) ([]models.CommitStatusState, error) {
	if filter.RepositoryID < 0 || filter.BeforeID < 0 || filter.Limit < 1 || filter.Limit > 101 ||
		!models.ValidCommitStatusContextFilter(filter.Context) || len(filter.State) > 128 {
		return nil, fmt.Errorf("invalid status filters or pagination")
	}
	// Walk stream anchors in cursor order and use the publication index to
	// find each stream's latest state. Only selected page rows need receipt
	// aggregation; sparse filters may still scan retained observations.
	rows, err := db.readDB.QueryContext(ctx, `
		WITH page AS MATERIALIZED (
			SELECT first.id AS first_id, chosen.*
			FROM commit_status_observations first
			JOIN commit_status_observations chosen ON chosen.id = (
				SELECT candidate.id FROM commit_status_observations candidate
				WHERE candidate.repository_id = first.repository_id
					AND candidate.commit_sha = first.commit_sha AND candidate.context_key = first.context_key
				ORDER BY candidate.created_at DESC, candidate.status_id DESC LIMIT 1
			)
			WHERE (? = 0 OR first.repository_id = ?)
				AND (? = 0 OR first.id < ?)
				AND (? = '' OR first.context_key = ?)
				AND NOT EXISTS (
					SELECT 1 FROM commit_status_observations earlier
					WHERE earlier.repository_id = first.repository_id
						AND earlier.commit_sha = first.commit_sha AND earlier.context_key = first.context_key
						AND earlier.id < first.id
				)
				AND (? = '' OR json_extract(chosen.snapshot, '$.state') = ?)
			ORDER BY first.id DESC LIMIT ?
		)
		SELECT chosen.first_id,
			(SELECT MAX(received_at_ms) FROM commit_status_observations other
				WHERE other.repository_id = chosen.repository_id
					AND other.commit_sha = chosen.commit_sha AND other.context_key = chosen.context_key),
			chosen.snapshot
		FROM page chosen ORDER BY chosen.first_id DESC`, filter.RepositoryID, filter.RepositoryID,
		filter.BeforeID, filter.BeforeID, filter.Context, strings.ToLower(filter.Context),
		filter.State, filter.State, filter.Limit)
	if err != nil {
		return nil, fmt.Errorf("list commit statuses: %w", err)
	}
	defer rows.Close()
	states := make([]models.CommitStatusState, 0)
	for rows.Next() {
		var state models.CommitStatusState
		var receivedAt int64
		var snapshot string
		if err := rows.Scan(&state.FirstObservationID, &receivedAt, &snapshot); err != nil {
			return nil, err
		}
		state.LastReceivedAt = time.UnixMilli(receivedAt).UTC()
		state.Event, err = models.DecodeCommitStatusEvent([]byte(snapshot))
		if err != nil {
			return nil, fmt.Errorf("decode stored commit status: %w", err)
		}
		states = append(states, state)
	}
	return states, rows.Err()
}
