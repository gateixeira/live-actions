package handlers

import (
	"time"

	"github.com/gateixeira/live-actions/internal/config"
	"github.com/gateixeira/live-actions/internal/database"
	"github.com/gateixeira/live-actions/internal/services"
	"github.com/gateixeira/live-actions/models"
)

type EventHandler interface {
	HandleEvent(eventData []byte, sequence *models.EventSequence) error
	GetEventType() string
	ExtractEventTimestamp(eventData []byte) (time.Time, error)
	ExtractOrderingKey(eventData []byte) (string, error)
	GetStatusPriority(eventData []byte) (int, error)
}

type WebhookHandler struct {
	db              database.DatabaseInterface
	handlers        map[string]EventHandler
	orderingService *services.EventOrderingService
}

func NewWebhookHandler(config *config.Config, db database.DatabaseInterface) *WebhookHandler {
	wh := &WebhookHandler{
		db:       db,
		handlers: make(map[string]EventHandler),
	}

	wh.orderingService = services.NewEventOrderingService(db, wh.processOrderedEvent)

	wh.RegisterHandler(NewWorkflowJobHandler(config, db))
	wh.RegisterHandler(NewWorkflowRunHandler(db))
	wh.RegisterHandler(NewCheckRunHandler(db))
	wh.RegisterHandler(NewCommitStatusHandler(db))

	// Replay workers must not observe an incomplete handler registry.
	wh.orderingService.Start()
	return wh
}

func (h *WebhookHandler) RegisterHandler(handler EventHandler) {
	h.handlers[handler.GetEventType()] = handler
}

// OrderingService returns the underlying EventOrderingService so callers
// (e.g. the readiness handler and metrics registration) can inspect queue
// depth/capacity. May be nil before Start() / after Shutdown().
func (h *WebhookHandler) OrderingService() *services.EventOrderingService {
	return h.orderingService
}
