package handlers

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gateixeira/live-actions/models"
	"github.com/gateixeira/live-actions/pkg/logger"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// GetCheckRunState returns a single observed check state. It does not contact
// GitHub or expose raw webhook payloads or headers.
func (h *APIHandler) GetCheckRunState() gin.HandlerFunc {
	return func(c *gin.Context) {
		repositoryID, repoErr := strconv.ParseInt(c.Param("repository_id"), 10, 64)
		checkRunID, checkErr := strconv.ParseInt(c.Param("check_run_id"), 10, 64)
		if repoErr != nil || checkErr != nil || repositoryID <= 0 || checkRunID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid check identity"})
			return
		}
		state, err := h.db.GetCheckRunState(c.Request.Context(), repositoryID, checkRunID)
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Check not found"})
			return
		}
		if err != nil {
			logger.Logger.Error("Failed to retrieve check state", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve check state"})
			return
		}
		c.JSON(http.StatusOK, state)
	}
}

// ListCheckRunStates returns observed checks in descending first-observation
// order. The exclusive cursor is stable for a retained check identity.
func (h *APIHandler) ListCheckRunStates() gin.HandlerFunc {
	return func(c *gin.Context) {
		repositoryID, repoErr := strconv.ParseInt(c.DefaultQuery("repository_id", "0"), 10, 64)
		appID, appErr := strconv.ParseInt(c.DefaultQuery("app_id", "0"), 10, 64)
		beforeID, cursorErr := strconv.ParseInt(c.DefaultQuery("before_id", "0"), 10, 64)
		limit, limitErr := strconv.Atoi(c.DefaultQuery("limit", "25"))
		status := c.Query("status")
		includeNative, nativeErr := strconv.ParseBool(c.DefaultQuery("include_native", "false"))
		if repoErr != nil || appErr != nil || cursorErr != nil || limitErr != nil || nativeErr != nil ||
			repositoryID < 0 || appID < -1 || beforeID < 0 || limit < 1 || limit > 100 || len(status) > 128 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid check filters or pagination"})
			return
		}
		// Only classify GitHub-owned Actions metadata for the configured public
		// GitHub host. Unknown/Enterprise sources remain visible by default.
		publicGitHub := h.config != nil && strings.EqualFold(h.config.Vars.GitHubHost, "github.com")
		filter := models.CheckRunFilter{
			RepositoryID: repositoryID, AppID: appID, Status: status,
			BeforeID: beforeID, Limit: limit + 1,
			ExcludeNativeActions: publicGitHub && !includeNative,
		}
		states, err := h.db.ListCheckRunStates(c.Request.Context(), filter)
		if err != nil {
			logger.Logger.Error("Failed to list observed checks", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list observed checks"})
			return
		}
		var nextBeforeID int64
		if len(states) > limit {
			states = states[:limit]
			nextBeforeID = states[len(states)-1].FirstObservationID
		}
		if states == nil {
			states = []models.CheckRunState{}
		}
		c.JSON(http.StatusOK, gin.H{"checks": states, "next_before_id": nextBeforeID})
	}
}

// GetCheckRunOptions returns dynamically discovered filter identities.
func (h *APIHandler) GetCheckRunOptions() gin.HandlerFunc {
	return func(c *gin.Context) {
		options, err := h.db.GetCheckRunOptions(c.Request.Context())
		if err != nil {
			logger.Logger.Error("Failed to discover check options", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to discover check options"})
			return
		}
		c.JSON(http.StatusOK, options)
	}
}
