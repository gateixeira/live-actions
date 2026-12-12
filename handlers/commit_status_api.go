package handlers

import (
	"net/http"
	"strconv"

	"github.com/gateixeira/live-actions/models"
	"github.com/gateixeira/live-actions/pkg/logger"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// ListCommitStatusStates returns observed legacy statuses, without pretending
// that a context or sender is a verified provider identity.
func (h *APIHandler) ListCommitStatusStates() gin.HandlerFunc {
	return func(c *gin.Context) {
		repoID, repoErr := strconv.ParseInt(c.DefaultQuery("repository_id", "0"), 10, 64)
		beforeID, cursorErr := strconv.ParseInt(c.DefaultQuery("before_id", "0"), 10, 64)
		limit, limitErr := strconv.Atoi(c.DefaultQuery("limit", "25"))
		contextName, state := c.Query("context"), c.Query("state")
		if repoErr != nil || cursorErr != nil || limitErr != nil || repoID < 0 || beforeID < 0 ||
			limit < 1 || limit > 100 || !models.ValidCommitStatusContextFilter(contextName) || len(state) > 128 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid status filters or pagination"})
			return
		}
		states, err := h.db.ListCommitStatusStates(c.Request.Context(), models.CommitStatusFilter{
			RepositoryID: repoID, Context: contextName, State: state, BeforeID: beforeID, Limit: limit + 1,
		})
		if err != nil {
			logger.Logger.Error("Failed to list commit statuses", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list commit statuses"})
			return
		}
		var nextBeforeID int64
		if len(states) > limit {
			states = states[:limit]
			nextBeforeID = states[len(states)-1].FirstObservationID
		}
		if states == nil {
			states = []models.CommitStatusState{}
		}
		c.JSON(http.StatusOK, gin.H{"statuses": states, "next_before_id": nextBeforeID})
	}
}
