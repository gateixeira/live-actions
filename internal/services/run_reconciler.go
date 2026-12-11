package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gateixeira/live-actions/internal/database"
	"github.com/gateixeira/live-actions/models"
	"github.com/gateixeira/live-actions/pkg/logger"
	"go.uber.org/zap"
)

const (
	reconciliationBatchSize    = 20
	maxReconciliationRedirects = 3
)

var repositorySegment = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

type runReconciliationStore interface {
	RunReconciliationUpperID(context.Context) (int64, error)
	ListRunReconciliationCandidates(context.Context, time.Time, int64, int64, int) ([]database.RunReconciliationCandidate, error)
	CompleteReconciledRun(context.Context, database.RunReconciliationCandidate, string, time.Time, time.Time) (bool, error)
}

// RunReconciler repairs missing terminal workflow events without changing
// webhook-only installations or treating elapsed time as a conclusion.
type RunReconciler struct {
	store    runReconciliationStore
	client   *http.Client
	host     string
	apiBase  string
	token    string
	interval time.Duration
	minAge   time.Duration
	notify   func(models.WorkflowUpdateEvent)
	cursor   int64
	upperID  int64
	retryAt  time.Time
}

// NewRunReconciler constructs a reconciler after validating the GitHub host,
// nonempty token, and positive sweep interval and minimum run age.
// It does not start background work; the caller owns the Run lifecycle.
func NewRunReconciler(store runReconciliationStore, host, token string, interval, minAge time.Duration, notify func(models.WorkflowUpdateEvent)) (*RunReconciler, error) {
	u, err := url.Parse("https://" + host)
	if err != nil || u.Host == "" || u.Host != host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("GITHUB_HOST must be a hostname with optional port")
	}
	if token == "" || interval <= 0 || minAge <= 0 {
		return nil, fmt.Errorf("reconciliation requires a token and positive durations")
	}
	host = normalizeReconciliationHost(u)
	apiBase := "https://" + host + "/api/v3"
	switch {
	case strings.EqualFold(host, "github.com"):
		apiBase = "https://api.github.com"
	case strings.HasSuffix(strings.ToLower(host), ".ghe.com"):
		apiBase = "https://api." + host
	}
	return &RunReconciler{
		store: store, host: host, apiBase: apiBase, token: token,
		interval: interval, minAge: minAge, notify: notify,
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: checkReconciliationRedirect,
		},
	}, nil
}

// Run performs an initial sweep immediately and then sweeps at the configured
// interval until ctx is canceled. Only one goroutine may call Run on a given
// reconciler at a time because it owns the mutable scan and backoff state.
func (r *RunReconciler) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	r.sweep(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.sweep(ctx)
		}
	}
}

// normalizeReconciliationHost treats an explicit default HTTPS port as
// equivalent to an omitted port, preserving non-default GHES ports.
func normalizeReconciliationHost(u *url.URL) string {
	host := strings.ToLower(u.Host)
	if u.Port() == "443" {
		return strings.TrimSuffix(host, ":443")
	}
	return host
}

// checkReconciliationRedirect allows repository rename/transfer redirects only
// within the trusted HTTPS origin of the initial API request.
func checkReconciliationRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) > maxReconciliationRedirects {
		return http.ErrUseLastResponse
	}
	origin := via[0].URL
	if origin.Scheme != "https" || req.URL.Scheme != origin.Scheme ||
		req.URL.User != nil || normalizeReconciliationHost(req.URL) != normalizeReconciliationHost(origin) {
		return http.ErrUseLastResponse
	}
	return nil
}

// endpoint derives only the repository path from a validated run URL.
// Credentials are never sent to the hostname supplied by webhook data.
func (r *RunReconciler) endpoint(candidate database.RunReconciliationCandidate) (string, error) {
	u, err := url.Parse(candidate.HTMLURL)
	if err != nil || u.Scheme != "https" || normalizeReconciliationHost(u) != r.host || u.User != nil {
		return "", fmt.Errorf("run URL does not match configured GitHub host")
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) != 5 || parts[2] != "actions" || parts[3] != "runs" ||
		parts[4] != strconv.FormatInt(candidate.ID, 10) ||
		!repositorySegment.MatchString(parts[0]) || !repositorySegment.MatchString(parts[1]) ||
		parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return "", fmt.Errorf("invalid workflow run URL")
	}
	return r.apiBase + "/repos/" + parts[0] + "/" + parts[1] + "/actions/runs/" + parts[4], nil
}

func (r *RunReconciler) sweep(ctx context.Context) {
	if ctx.Err() != nil || time.Now().Before(r.retryAt) {
		return
	}
	if r.upperID == 0 {
		upperID, err := r.store.RunReconciliationUpperID(ctx)
		if err != nil {
			logger.Logger.Warn("Failed to capture workflow reconciliation scan bound", zap.Error(err))
			return
		}
		if upperID == 0 {
			return
		}
		r.upperID = upperID
	}
	candidates, err := r.store.ListRunReconciliationCandidates(ctx, time.Now().Add(-r.minAge), r.cursor, r.upperID, reconciliationBatchSize)
	if err != nil {
		logger.Logger.Warn("Failed to select workflow runs for reconciliation", zap.Error(err))
		return
	}
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return
		}
		if err := r.reconcile(ctx, candidate); err != nil {
			logger.Logger.Warn("Workflow run reconciliation failed", zap.Int64("run_id", candidate.ID), zap.Error(err))
		}
		if time.Now().Before(r.retryAt) {
			return
		}
		// Keep a throttled candidate eligible for the next sweep.
		r.cursor = candidate.ID
	}
	if len(candidates) < reconciliationBatchSize || r.cursor >= r.upperID {
		r.cursor, r.upperID = 0, 0
	}
}

func (r *RunReconciler) reconcile(ctx context.Context, candidate database.RunReconciliationCandidate) error {
	endpoint, err := r.endpoint(candidate)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if isReconciliationRateLimited(resp) {
			now := time.Now()
			r.retryAt = now.Add(max(r.interval, time.Minute))
			if seconds, err := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 32); err == nil && seconds > 0 {
				if until := now.Add(time.Duration(seconds) * time.Second); until.After(r.retryAt) {
					r.retryAt = until
				}
			}
			if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && resp.Header.Get("X-RateLimit-Remaining") == "0" {
				if until := time.Unix(reset, 0); until.After(r.retryAt) {
					r.retryAt = until
				}
			}
		}
		return fmt.Errorf("GitHub workflow run API returned HTTP %d", resp.StatusCode)
	}

	var run struct {
		models.WorkflowRun
		Repository models.Repository `json:"repository"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&run); err != nil {
		return fmt.Errorf("invalid GitHub workflow run response: %w", err)
	}
	if run.ID != candidate.ID {
		return fmt.Errorf("GitHub response run ID mismatch")
	}
	if run.Status != "completed" {
		return nil
	}
	if run.Conclusion == "" || run.UpdatedAt.IsZero() {
		return fmt.Errorf("completed GitHub run missing conclusion or update timestamp")
	}
	changed, err := r.store.CompleteReconciledRun(ctx, candidate, run.Conclusion, run.UpdatedAt, run.RunStartedAt)
	if err != nil {
		return err
	}
	if changed {
		logger.Logger.Info("Reconciled missing workflow completion", zap.Int64("run_id", candidate.ID))
		if r.notify != nil {
			run.RepositoryName = run.Repository.Name
			if run.HtmlUrl == "" {
				run.HtmlUrl = candidate.HTMLURL
			}
			r.notify(models.WorkflowUpdateEvent{
				Type: "run", Action: "completed", ID: candidate.ID,
				Status: "completed", Timestamp: time.Now().UTC().Format(time.RFC3339),
				WorkflowRun: run.WorkflowRun,
			})
		}
	}
	return nil
}

// isReconciliationRateLimited distinguishes GitHub's rate-limit responses
// from repository-specific authorization failures such as SSO denials.
func isReconciliationRateLimited(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if resp.StatusCode != http.StatusForbidden {
		return false
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" {
		return true
	}
	var failure struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&failure); err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(failure.Message), "rate limit")
}
