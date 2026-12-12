package database

import (
	"context"
	"database/sql"
	"time"

	"github.com/gateixeira/live-actions/models"
)

// DatabaseInterface defines the contract for database operations
type DatabaseInterface interface {
	// Workflow Jobs
	AddOrUpdateJob(ctx context.Context, workflowJob models.WorkflowJob, eventTimestamp time.Time) (bool, error)
	GetWorkflowJobByID(ctx context.Context, jobID int64) (models.WorkflowJob, error)
	GetWorkflowJobsByRunID(ctx context.Context, runID int64) ([]models.WorkflowJob, error)
	GetCurrentJobCounts(ctx context.Context) (int, int, error)

	// Workflow Runs
	AddOrUpdateRun(ctx context.Context, workflowRun models.WorkflowRun, eventTimestamp time.Time) (bool, error)
	GetWorkflowRunsPaginated(ctx context.Context, page int, limit int, repo string, status string) ([]models.WorkflowRun, int, error)

	// External check observations
	StoreCheckRunObservation(ctx context.Context, event models.CheckRunEvent, deliveryID string, receivedAt time.Time) (bool, error)
	ListCheckRunObservations(ctx context.Context, repositoryID, checkRunID, afterID int64, limit int) ([]models.CheckRunObservation, error)

	// GetCheckRunState returns the strongest observed state, not an authoritative live status.
	GetCheckRunState(ctx context.Context, repositoryID, checkRunID int64) (models.CheckRunState, error)

	// ListCheckRunStates returns a filtered page of representative observations.
	ListCheckRunStates(ctx context.Context, filter models.CheckRunFilter) ([]models.CheckRunState, error)

	// GetCheckRunOptions discovers retained repository and provider identities.
	GetCheckRunOptions(ctx context.Context) (models.CheckRunOptions, error)

	// Legacy commit status observations
	StoreCommitStatusObservation(ctx context.Context, event models.CommitStatusEvent, deliveryID string, receivedAt time.Time) (bool, error)
	ListCommitStatusStates(ctx context.Context, filter models.CommitStatusFilter) ([]models.CommitStatusState, error)

	// Metrics Snapshots
	InsertMetricsSnapshot(ctx context.Context, running, queued int) error
	GetMetricsHistory(ctx context.Context, since time.Duration) ([]models.MetricsSnapshot, error)
	GetMetricsSummary(ctx context.Context, since time.Duration) (map[string]float64, error)

	// Webhook Events
	StoreWebhookEvent(ctx context.Context, event *models.OrderedEvent) error
	StoreWebhookEvents(ctx context.Context, events []*models.OrderedEvent) error
	GetPendingEventsGrouped(ctx context.Context, limit int) ([]*models.OrderedEvent, error)
	GetPendingEventsByAge(ctx context.Context, maxAge time.Duration, limit int) ([]*models.OrderedEvent, error)
	MarkEventProcessed(ctx context.Context, deliveryID string) error
	MarkEventFailed(ctx context.Context, deliveryID string) error

	// Cleanup
	CleanupOldData(ctx context.Context, retentionPeriod time.Duration) (int64, int64, int64, error)
	CleanupStaleJobs(ctx context.Context, threshold time.Duration) (int64, error)

	// Repositories
	GetRepositories(ctx context.Context) ([]string, error)

	// Failure Analytics
	GetFailureAnalytics(ctx context.Context, since time.Duration, repo string) (*models.FailureAnalytics, error)
	GetFailureTrend(ctx context.Context, since time.Duration, repo string) ([]models.FailureTrendPoint, error)

	// Label Demand
	GetLabelDemandSummary(ctx context.Context, since time.Duration, repo string) ([]models.LabelDemandSummary, error)
	GetLabelDemandTrend(ctx context.Context, since time.Duration, repo string) ([]models.LabelDemandTrendPoint, error)
	GetCurrentJobCountsByLabel(ctx context.Context) ([]LabelJobCount, error)
}

// DBWrapper wraps separate read and write *sql.DB handles to the same SQLite
// file and implements DatabaseInterface. Splitting the pools lets WAL readers
// run concurrently with the (single) writer instead of being serialized
// behind it.
type DBWrapper struct {
	writeDB      *sql.DB
	readDB       *sql.DB
	checkOptions checkOptionsCache
}

// NewDBWrapper creates a new DBWrapper instance backed by separate write and
// read connection pools. Both handles must point at the same database file.
func NewDBWrapper(writeDB, readDB *sql.DB) DatabaseInterface {
	return &DBWrapper{writeDB: writeDB, readDB: readDB}
}
