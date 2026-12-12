package handlers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gateixeira/live-actions/internal/services"
	"github.com/gateixeira/live-actions/models"
)

type commitStatusStore interface {
	StoreCommitStatusObservation(context.Context, models.CommitStatusEvent, string, time.Time) (bool, error)
}

// CommitStatusHandler handles GitHub's legacy status event for any publisher.
type CommitStatusHandler struct {
	db     commitStatusStore
	notify func()
}

// NewCommitStatusHandler constructs a transport-neutral status handler.
func NewCommitStatusHandler(db commitStatusStore) *CommitStatusHandler {
	return &CommitStatusHandler{db: db, notify: SendExternalChecksUpdate}
}

// GetEventType returns the GitHub event name.
func (h *CommitStatusHandler) GetEventType() string { return "status" }

// ExtractEventTimestamp uses the native publication time.
func (h *CommitStatusHandler) ExtractEventTimestamp(data []byte) (time.Time, error) {
	event, err := models.DecodeCommitStatusEvent(data)
	return event.CreatedAt, err
}

// ExtractOrderingKey identifies the case-insensitive context stream.
func (h *CommitStatusHandler) ExtractOrderingKey(data []byte) (string, error) {
	event, err := models.DecodeCommitStatusEvent(data)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("status_%d_%s_%s", event.Repository.ID, event.SHA, strings.ToLower(event.Context)), nil
}

// GetStatusPriority is neutral: a newer pending publication may supersede success.
func (h *CommitStatusHandler) GetStatusPriority(data []byte) (int, error) {
	_, err := models.DecodeCommitStatusEvent(data)
	return 0, err
}

// HandleEvent persists a publication and invalidates the view after insertion.
func (h *CommitStatusHandler) HandleEvent(data []byte, sequence *models.EventSequence) error {
	event, err := models.DecodeCommitStatusEvent(data)
	if err != nil {
		return fmt.Errorf("invalid status observation: %v: %w", err, services.ErrPermanent)
	}
	if sequence == nil || strings.TrimSpace(sequence.DeliveryID) == "" || sequence.ReceivedAt.IsZero() {
		return fmt.Errorf("missing status delivery metadata: %w", services.ErrPermanent)
	}
	inserted, err := h.db.StoreCommitStatusObservation(context.Background(), event, sequence.DeliveryID, sequence.ReceivedAt)
	if err != nil {
		return fmt.Errorf("store status observation: %w", err)
	}
	if inserted && h.notify != nil {
		h.notify()
	}
	return nil
}
