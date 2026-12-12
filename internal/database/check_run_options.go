package database

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/gateixeira/live-actions/models"
)

const (
	checkOptionLimit         = 500
	checkOptionsTTL          = 30 * time.Second
	checkOptionsQueryTimeout = 10 * time.Second
)

// One cache per database wrapper, shared by both views and all HTTP clients.
// Results are immutable internally; callers receive independent slice copies.
type checkOptionsCache struct {
	mu      sync.Mutex
	value   models.CheckRunOptions
	expires time.Time
	flight  *checkOptionsFlight
}

type checkOptionsFlight struct {
	done  chan struct{}
	value models.CheckRunOptions
	err   error
}

func cloneCheckOptions(value models.CheckRunOptions) models.CheckRunOptions {
	value.Repositories = slices.Clone(value.Repositories)
	value.Providers = slices.Clone(value.Providers)
	return value
}

func (cache *checkOptionsCache) get(ctx context.Context, load func(context.Context) (models.CheckRunOptions, error)) (models.CheckRunOptions, error) {
	if err := ctx.Err(); err != nil {
		return models.CheckRunOptions{}, err
	}
	cache.mu.Lock()
	if time.Now().Before(cache.expires) {
		value := cache.value
		cache.mu.Unlock()
		return cloneCheckOptions(value), nil
	}
	flight := cache.flight
	if flight == nil {
		flight = &checkOptionsFlight{done: make(chan struct{})}
		cache.flight = flight
		// A disconnected caller must not cancel other clients' shared query.
		// The query has its own deadline and errors are never cached.
		go cache.refresh(flight, load)
	}
	cache.mu.Unlock()

	select {
	case <-ctx.Done():
		return models.CheckRunOptions{}, ctx.Err()
	case <-flight.done:
		if err := ctx.Err(); err != nil {
			return models.CheckRunOptions{}, err
		}
		return cloneCheckOptions(flight.value), flight.err
	}
}

func (cache *checkOptionsCache) refresh(flight *checkOptionsFlight, load func(context.Context) (models.CheckRunOptions, error)) {
	ctx, cancel := context.WithTimeout(context.Background(), checkOptionsQueryTimeout)
	defer cancel()
	value, err := load(ctx)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	flight.value, flight.err = value, err
	if err == nil {
		cache.value = value
		cache.expires = time.Now().Add(checkOptionsTTL)
	}
	cache.flight = nil
	close(flight.done)
}

// GetCheckRunOptions discovers repository and app IDs from retained evidence.
// Labels are descriptive only; the identity is never derived from the name.
// Options can include historical providers and are independent of pagination.
func (db *DBWrapper) GetCheckRunOptions(ctx context.Context) (models.CheckRunOptions, error) {
	return db.checkOptions.get(ctx, db.queryCheckRunOptions)
}

func (db *DBWrapper) queryCheckRunOptions(ctx context.Context) (models.CheckRunOptions, error) {
	options := models.CheckRunOptions{
		Repositories: make([]models.CheckRunOption, 0),
		Providers:    make([]models.CheckRunOption, 0),
	}
	rows, err := db.readDB.QueryContext(ctx, `
		WITH candidates AS (
			SELECT 'repo' AS kind, repository_id AS identity,
				json_extract(snapshot, '$.repository.full_name') AS label, received_at_ms, id, 'check' AS source
			FROM check_run_observations
			UNION ALL
			SELECT 'repo', repository_id,
				json_extract(snapshot, '$.repository.full_name'), received_at_ms, id, 'status'
			FROM commit_status_observations
			UNION ALL
			SELECT 'app',
				CASE WHEN COALESCE(json_extract(snapshot, '$.check_run.app.id'), 0) > 0
					THEN json_extract(snapshot, '$.check_run.app.id') ELSE -1 END,
				COALESCE(NULLIF(json_extract(snapshot, '$.check_run.app.name'), ''),
					NULLIF(json_extract(snapshot, '$.check_run.app.slug'), ''), ''), received_at_ms, id, 'check'
			FROM check_run_observations
		), ranked AS (
			SELECT *, ROW_NUMBER() OVER (
				PARTITION BY kind, identity ORDER BY (label <> '') DESC, received_at_ms DESC, id DESC, source DESC
			) AS rank FROM candidates
		), ordered AS (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY kind ORDER BY label COLLATE NOCASE, identity) AS position
			FROM ranked WHERE rank = 1
		)
		SELECT kind, identity, label FROM ordered WHERE position <= ?
		ORDER BY kind, position`, checkOptionLimit+1)
	if err != nil {
		return models.CheckRunOptions{}, fmt.Errorf("discover check options: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var option models.CheckRunOption
		if err := rows.Scan(&kind, &option.ID, &option.Label); err != nil {
			return models.CheckRunOptions{}, err
		}
		target := &options.Repositories
		if kind == "app" {
			target = &options.Providers
			if option.ID == -1 {
				option.Label = "Unidentified provider"
			} else if option.Label == "" {
				option.Label = fmt.Sprintf("App #%d", option.ID)
			}
		}
		if len(*target) == checkOptionLimit {
			options.Truncated = true
			continue
		}
		*target = append(*target, option)
	}
	return options, rows.Err()
}
