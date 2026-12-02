package handler

import (
	"net/http"

	"webos-backend/internal/database"

	"github.com/gin-gonic/gin"
)

// ExternalAISendHandler handles POST /api/ai/send — external API with token auth.
func ExternalAISendHandler(c *gin.Context) {
	// Extract Bearer token
	token, ok := extractBearerToken(c.GetHeader("Authorization"))
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing or invalid Authorization header"})
		return
	}

	if !database.ValidateAPIToken(token) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired token"})
		return
	}

	var req struct {
		ConversationID string `json:"conversationId"`
		Message        string `json:"message"`
		ClientID       string `json:"clientId"`
		ProviderID     string `json:"providerId"`
		Model          string `json:"model"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Message == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "message is required"})
		return
	}

	// Default to "api" for REST API clients
	clientID := req.ClientID
	if clientID == "" {
		clientID = "api"
	}

	// All messages (including commands) go through ChatService
	result := chatSvc.SendMessage(req.ConversationID, req.Message, clientID, req.ProviderID, req.Model)
	if !result.Accepted {
		errMsg := result.Reason
		if errMsg == "" {
			errMsg = "enqueue failed"
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": errMsg})
		return
	}

	conversationID := result.ConversationID
	c.JSON(http.StatusOK, gin.H{"ok": true, "conversationId": conversationID})
}
