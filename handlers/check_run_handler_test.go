package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gateixeira/live-actions/internal/database"
	"github.com/gateixeira/live-actions/internal/services"
	"github.com/gateixeira/live-actions/models"
	"github.com/stretchr/testify/require"
)

const checkRunCreatedPayload = `{"action":"created","repository":{"id":12,"full_name":"owner/repo"},"check_run":{"id":41,"name":"Quality Gate","head_sha":"0123456789012345678901234567890123456789","status":"queued","started_at":null,"app":null}}`

type checkStoreStub struct {
	event      models.CheckRunEvent
	deliveryID string
	receivedAt time.Time
	inserted   bool
	err        error
}

func (s *checkStoreStub) StoreCheckRunObservation(_ context.Context, event models.CheckRunEvent, deliveryID string, receivedAt time.Time) (bool, error) {
	s.event, s.deliveryID, s.receivedAt = event, deliveryID, receivedAt
	return s.inserted, s.err
}

func TestCheckRunHandlerPersistsBeforeInvalidation(t *testing.T) {
	store := &checkStoreStub{inserted: true}
	h := NewCheckRunHandler(store)
	notifications := 0
	h.notify = func() { notifications++ }
	payload := []byte(checkRunCreatedPayload)
	sequence := &models.EventSequence{DeliveryID: "delivery", ReceivedAt: time.Now()}
	require.NoError(t, h.HandleEvent(payload, sequence))
	require.Equal(t, 1, notifications)
	require.Equal(t, sequence.DeliveryID, store.deliveryID)
	require.Equal(t, sequence.ReceivedAt, store.receivedAt)
	require.Equal(t, int64(41), store.event.CheckRun.ID)
	require.Nil(t, store.event.CheckRun.App)
	store.inserted = false
	require.NoError(t, h.HandleEvent(payload, sequence))
	require.Equal(t, 1, notifications)
	store.err = context.DeadlineExceeded
	require.ErrorIs(t, h.HandleEvent(payload, sequence), context.DeadlineExceeded)
	require.Equal(t, 1, notifications)
	require.ErrorIs(t, h.HandleEvent([]byte("{"), sequence), services.ErrPermanent)
	require.ErrorIs(t, h.HandleEvent(payload, nil), services.ErrPermanent)
}

func TestCheckRunHandlerOrderingMetadata(t *testing.T) {
	h := NewCheckRunHandler(nil)
	payload := []byte(checkRunCreatedPayload)
	stamp, err := h.ExtractEventTimestamp(payload)
	require.NoError(t, err)
	require.True(t, stamp.IsZero())
	key, err := h.ExtractOrderingKey(payload)
	require.NoError(t, err)
	require.Equal(t, "check_run_12_41", key)
	priority, err := h.GetStatusPriority(payload)
	require.NoError(t, err)
	require.Zero(t, priority)
}

func TestCheckRunWebhookAndStateAPI(t *testing.T) {
	router, cfg := setupWebhookTest()
	writeDB, readDB, err := database.InitDB(filepath.Join(t.TempDir(), "checks.db"))
	require.NoError(t, err)
	defer writeDB.Close()
	defer readDB.Close()
	db := database.NewDBWrapper(writeDB, readDB)
	h := NewWebhookHandler(cfg, db)
	h.handlers["check_run"].(*CheckRunHandler).notify = func() {}
	defer h.Shutdown()
	router.POST("/webhook", ValidateGitHubWebhook(cfg), h.Handle())
	api := NewAPIHandler(cfg, db)
	router.GET("/api/external-checks/:repository_id/:check_run_id", api.GetCheckRunState())

	send := func(delivery, payload string) int {
		req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(payload))
		req.Header.Set(GitHubEventHeader, "check_run")
		req.Header.Set(GitHubDeliveryHeader, delivery)
		req.Header.Set(GitHubSignatureHeader, signPayload(cfg.Vars.WebhookSecret, []byte(payload)))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	require.Equal(t, http.StatusOK, send("ignored", `{"action":"rerequested"}`))
	require.Equal(t, http.StatusBadRequest, send("invalid", `{"action":"created"}`))
	require.Equal(t, http.StatusAccepted, send("created", checkRunCreatedPayload))
	// Direct Ingest is also the entry point used by the WebSocket adapter.
	done := strings.Replace(checkRunCreatedPayload, `"action":"created"`, `"action":"completed"`, 1)
	done = strings.Replace(done, `"status":"queued"`, `"status":"completed","conclusion":"success","completed_at":"2026-12-11T12:00:00Z"`, 1)
	require.Equal(t, http.StatusAccepted, h.Ingest("check_run", "completed", []byte(done)).Status)
	require.Equal(t, http.StatusAccepted, send("created", checkRunCreatedPayload))

	require.Eventually(t, func() bool {
		state, err := db.GetCheckRunState(context.Background(), 12, 41)
		return err == nil && state.Observation.Event.CheckRun.Status == "completed"
	}, 3*time.Second, 10*time.Millisecond)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/external-checks/12/41", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var state models.CheckRunState
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &state))
	require.Equal(t, "success", state.Observation.Event.CheckRun.Conclusion)
	require.True(t, state.OrderingUncertain)
	for path, expected := range map[string]int{
		"/api/external-checks/12/0":   http.StatusBadRequest,
		"/api/external-checks/12/999": http.StatusNotFound,
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, expected, w.Code)
	}
}
