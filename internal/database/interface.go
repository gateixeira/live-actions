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

	// Optional workflow run reconciliation
	// RunReconciliationUpperID captures the maximum run ID for a bounded scan.
	RunReconciliationUpperID(ctx context.Context) (int64, error)
	// ListRunReconciliationCandidates selects aged nonterminal snapshots in ID order.
	ListRunReconciliationCandidates(ctx context.Context, cutoff time.Time, afterID, throughID int64, limit int) ([]RunReconciliationCandidate, error)
	// CompleteReconciledRun applies a confirmed completion only to an unchanged snapshot.
	CompleteReconciledRun(ctx context.Context, candidate RunReconciliationCandidate, conclusion string, updatedAt, runStartedAt time.Time) (bool, error)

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
	writeDB *sql.DB
	readDB  *sql.DB
}

// NewDBWrapper creates a new DBWrapper instance backed by separate write and
// read connection pools. Both handles must point at the same database file.
func NewDBWrapper(writeDB, readDB *sql.DB) DatabaseInterface {
	return &DBWrapper{writeDB: writeDB, readDB: readDB}
}
