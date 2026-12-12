package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/internal/database"
	"github.com/stretchr/testify/require"
)

func TestCommitStatusIngestAndAPI(t *testing.T) {
	router, cfg := setupWebhookTest()
	writeDB, readDB, err := database.InitDB(filepath.Join(t.TempDir(), "status.db"))
	require.NoError(t, err)
	defer writeDB.Close()
	defer readDB.Close()
	db := database.NewDBWrapper(writeDB, readDB)
	h := NewWebhookHandler(cfg, db)
	h.handlers["status"].(*CommitStatusHandler).notify = func() {}
	defer h.Shutdown()
	payload := []byte(`{"id":41,"repository":{"id":12,"full_name":"owner/repo"},"sha":"0123456789012345678901234567890123456789","context":"ci/custom","state":"success","created_at":"2026-12-11T12:00:00Z"}`)
	require.Equal(t, http.StatusAccepted, h.Ingest("status", "delivery", payload).Status)
	require.Equal(t, http.StatusBadRequest, h.Ingest("status", "bad", []byte("{}")).Status)
	router.GET("/api/commit-statuses", NewAPIHandler(cfg, db).ListCommitStatusStates())
	require.Eventually(t, func() bool {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/commit-statuses?state=success", nil))
		return w.Code == http.StatusOK && strings.Contains(w.Body.String(), "ci/custom")
	}, 3*time.Second, 10*time.Millisecond)
	running, queued, err := db.GetCurrentJobCounts(context.Background())
	require.NoError(t, err)
	require.Zero(t, running)
	require.Zero(t, queued)
}
