package database

import (
	"context"
	"fmt"
	"time"

	"github.com/gateixeira/live-actions/models"
)

// nativeTimeLayout is fixed-width UTC with nanosecond precision for lexical ordering.
const nativeTimeLayout = "2006-01-02T15:04:05.000000000Z"

// checkEvidenceColumns and checkEvidenceOrder are shared by detail and list
// queries so native timestamp and tie-break rules cannot diverge.
const checkEvidenceColumns = `
	id, repository_id, check_run_id, delivery_id, received_at_ms, snapshot,
	json_extract(snapshot, '$.check_run.status') AS native_status,
	COALESCE(json_extract(snapshot, '$.check_run.conclusion'), '') AS conclusion,
	event_time`

const checkEvidenceOrder = "event_time DESC, (native_status = 'completed') DESC, delivery_id DESC"

// Aggregate all retained evidence, not just comparisons to the representative.
// Conflicting values within one timestamp are ambiguous. If any observation
// lacks a timestamp, any differing status/conclusion is incomparable.
// Grouping avoids a quadratic self-join for identities with long histories.
const checkUncertaintyQuery = `
	SELECT COALESCE(
		MAX(min_status <> max_status OR min_conclusion <> max_conclusion)
		OR (MAX(event_time IS NULL) AND
			(MIN(min_status) <> MAX(max_status) OR MIN(min_conclusion) <> MAX(max_conclusion))),
		0)
	FROM (
		SELECT event_time,
			MIN(native_status) AS min_status, MAX(native_status) AS max_status,
			MIN(conclusion) AS min_conclusion, MAX(conclusion) AS max_conclusion
		FROM evidence
		WHERE repository_id = chosen.repository_id AND check_run_id = chosen.check_run_id
		GROUP BY event_time
	)`

type checkStateScanner interface {
	Scan(...any) error
}

func scanCheckState(row checkStateScanner) (models.CheckRunState, error) {
	var state models.CheckRunState
	var receivedAt, lastReceivedAt int64
	var snapshot string
	err := row.Scan(&state.Observation.ID, &state.Observation.DeliveryID, &receivedAt, &snapshot,
		&lastReceivedAt, &state.OrderingUncertain, &state.FirstObservationID)
	if err != nil {
		return models.CheckRunState{}, err
	}
	state.Observation.ReceivedAt = time.UnixMilli(receivedAt).UTC()
	state.LastReceivedAt = time.UnixMilli(lastReceivedAt).UTC()
	state.Observation.Event, err = models.DecodeCheckRunEvent([]byte(snapshot))
	if err != nil {
		return models.CheckRunState{}, fmt.Errorf("decode check state: %w", err)
	}
	return state, nil
}

// GetCheckRunState selects a representative observation by native event
// timestamps, not receipt order. Competing evidence with incomparable
// timestamps is flagged. An absent identity returns sql.ErrNoRows.
func (db *DBWrapper) GetCheckRunState(ctx context.Context, repositoryID, checkRunID int64) (models.CheckRunState, error) {
	if repositoryID <= 0 || checkRunID <= 0 {
		return models.CheckRunState{}, fmt.Errorf("invalid check identity")
	}
	return scanCheckState(db.readDB.QueryRowContext(ctx, `
		WITH evidence AS (
			SELECT `+checkEvidenceColumns+`
			FROM check_run_observations
			WHERE repository_id = ? AND check_run_id = ?
		), chosen AS (
			SELECT * FROM evidence ORDER BY `+checkEvidenceOrder+` LIMIT 1
		)
		SELECT chosen.id, chosen.delivery_id, chosen.received_at_ms, chosen.snapshot,
			(SELECT MAX(received_at_ms) FROM evidence),
			(`+checkUncertaintyQuery+`),
			(SELECT MIN(id) FROM evidence)
		FROM chosen`, repositoryID, checkRunID))
}

// ListCheckRunStates returns one representative per retained identity. Status
// and app filters apply after projection. Ordering uses the immutable first
// local observation ID rather than claiming a provider execution order.
// Limit may be 101 to permit a 100-row API page plus a next-page sentinel.
func (db *DBWrapper) ListCheckRunStates(ctx context.Context, filter models.CheckRunFilter) ([]models.CheckRunState, error) {
	if filter.RepositoryID < 0 || filter.AppID < -1 || filter.BeforeID < 0 ||
		filter.Limit < 1 || filter.Limit > 101 || len(filter.Status) > 128 {
		return nil, fmt.Errorf("invalid check filters or pagination")
	}
	// Walk first observations in descending cursor order and project each
	// candidate using its indexed identity. Avoid ranking the entire retained
	// history on every refresh; selective filters may still require a scan.
	rows, err := db.readDB.QueryContext(ctx, `
		WITH evidence AS NOT MATERIALIZED (
			SELECT `+checkEvidenceColumns+` FROM check_run_observations
		), page AS MATERIALIZED (
			SELECT chosen.*, first.id AS first_id
			FROM check_run_observations first
			JOIN evidence chosen ON chosen.id = (
				SELECT candidate.id FROM evidence candidate
				WHERE candidate.repository_id = first.repository_id AND candidate.check_run_id = first.check_run_id
				ORDER BY `+checkEvidenceOrder+` LIMIT 1
			)
			WHERE (? = 0 OR first.repository_id = ?)
				AND (? = 0 OR first.id < ?)
				AND NOT EXISTS (
					SELECT 1 FROM check_run_observations earlier
					WHERE earlier.repository_id = first.repository_id AND earlier.check_run_id = first.check_run_id
						AND earlier.id < first.id
				)
				AND (? = '' OR chosen.native_status = ?)
				AND (NOT ? OR NOT (
					COALESCE(json_extract(chosen.snapshot, '$.check_run.app.slug'), '') = 'github-actions'
					AND COALESCE(json_extract(chosen.snapshot, '$.check_run.app.owner.login'), '') = 'github'
					AND COALESCE(json_extract(chosen.snapshot, '$.check_run.app.id'), 0) > 0))
				AND (? = 0 OR
					CASE WHEN COALESCE(json_extract(chosen.snapshot, '$.check_run.app.id'), 0) > 0
						THEN json_extract(chosen.snapshot, '$.check_run.app.id') ELSE -1 END = ?)
			ORDER BY first.id DESC LIMIT ?
		)
		SELECT chosen.id, chosen.delivery_id, chosen.received_at_ms, chosen.snapshot,
			(SELECT MAX(received_at_ms) FROM check_run_observations other
				WHERE other.repository_id = chosen.repository_id AND other.check_run_id = chosen.check_run_id),
			(`+checkUncertaintyQuery+`), chosen.first_id
		FROM page chosen ORDER BY chosen.first_id DESC`,
		filter.RepositoryID, filter.RepositoryID, filter.BeforeID, filter.BeforeID,
		filter.Status, filter.Status, filter.ExcludeNativeActions, filter.AppID, filter.AppID, filter.Limit)
	if err != nil {
		return nil, fmt.Errorf("list check states: %w", err)
	}
	defer rows.Close()

	states := make([]models.CheckRunState, 0)
	for rows.Next() {
		state, err := scanCheckState(rows)
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, rows.Err()
}
