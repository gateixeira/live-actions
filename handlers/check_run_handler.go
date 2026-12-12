package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gateixeira/live-actions/internal/services"
	"github.com/gateixeira/live-actions/models"
)

var errIgnoredCheckAction = errors.New("unsupported check_run action")

// checkObservationStore is the persistence contract required by the handler.
type checkObservationStore interface {
	StoreCheckRunObservation(context.Context, models.CheckRunEvent, string, time.Time) (bool, error)
}

// CheckRunHandler accepts standard GitHub check_run observations independently
// of the provider and the workflow-run/job lifecycle.
type CheckRunHandler struct {
	db     checkObservationStore
	notify func()
}

// NewCheckRunHandler constructs the transport-independent check handler.
func NewCheckRunHandler(db checkObservationStore) *CheckRunHandler {
	return &CheckRunHandler{db: db, notify: SendExternalChecksUpdate}
}

// GetEventType returns the GitHub webhook event name.
func (h *CheckRunHandler) GetEventType() string {
	return "check_run"
}

func decodeCheckObservation(data []byte) (models.CheckRunEvent, error) {
	var envelope struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return models.CheckRunEvent{}, err
	}
	switch envelope.Action {
	case "created", "completed":
		return models.DecodeCheckRunEvent(data)
	case "":
		return models.CheckRunEvent{}, fmt.Errorf("missing check_run action")
	default:
		return models.CheckRunEvent{}, errIgnoredCheckAction
	}
}

// ExtractEventTimestamp returns the observed native lifecycle timestamp.
// Zero means GitHub did not supply one; receipt time must not substitute it.
func (h *CheckRunHandler) ExtractEventTimestamp(data []byte) (time.Time, error) {
	event, err := decodeCheckObservation(data)
	if err != nil {
		return time.Time{}, err
	}
	stamp := event.CheckRun.StartedAt
	if event.CheckRun.Status == "completed" {
		stamp = event.CheckRun.CompletedAt
	}
	if stamp == nil {
		return time.Time{}, nil
	}
	return *stamp, nil
}

// ExtractOrderingKey scopes the queue key to the check's stable identity.
func (h *CheckRunHandler) ExtractOrderingKey(data []byte) (string, error) {
	event, err := decodeCheckObservation(data)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("check_run_%d_%d", event.Repository.ID, event.CheckRun.ID), nil
}

// GetStatusPriority returns a neutral queue priority. Observation persistence
// is independent of replay ordering and never uses workflow status priorities.
func (h *CheckRunHandler) GetStatusPriority(data []byte) (int, error) {
	_, err := decodeCheckObservation(data)
	return 0, err
}

// HandleEvent saves the typed observation with the original receipt time and
// invalidates the view only after a successful, nonduplicate insert.
func (h *CheckRunHandler) HandleEvent(data []byte, sequence *models.EventSequence) error {
	event, err := decodeCheckObservation(data)
	if errors.Is(err, errIgnoredCheckAction) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("invalid check_run observation: %v: %w", err, services.ErrPermanent)
	}
	if sequence == nil || strings.TrimSpace(sequence.DeliveryID) == "" || sequence.ReceivedAt.IsZero() {
		return fmt.Errorf("missing check_run delivery metadata: %w", services.ErrPermanent)
	}
	inserted, err := h.db.StoreCheckRunObservation(context.Background(), event, sequence.DeliveryID, sequence.ReceivedAt)
	if err != nil {
		return fmt.Errorf("store check_run observation: %w", err)
	}
	if inserted && h.notify != nil {
		h.notify()
	}
	return nil
}
