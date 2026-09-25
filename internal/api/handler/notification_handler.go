package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"vngrocery/internal/api/dto"
	"vngrocery/internal/api/middleware"
	"vngrocery/internal/domain"
	notificationsvc "vngrocery/internal/service/notification"
)

type NotificationHandler struct{ service *notificationsvc.Service }

func NewNotificationHandler(service *notificationsvc.Service) *NotificationHandler {
	return &NotificationHandler{service: service}
}

// List serves the caller's own messages. There is no way to read anyone
// else's: the user id comes from the token, never from the query string.
func (h *NotificationHandler) List(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	limit, _ := strconv.Atoi(c.Query("limit"))
	items, unread, err := h.service.List(c.Request.Context(), principal.UserID, limit)
	if err != nil {
		h.writeError(c, err)
		return
	}

	response := dto.NotificationListResponse{Items: make([]dto.NotificationResponse, 0, len(items)), Unread: unread}
	for _, item := range items {
		response.Items = append(response.Items, toNotificationResponse(item))
	}
	c.JSON(http.StatusOK, response)
}

func (h *NotificationHandler) MarkRead(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	notification, err := h.service.MarkRead(c.Request.Context(), principal.UserID, c.Param("notificationId"))
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, toNotificationResponse(notification))
}

func (h *NotificationHandler) MarkAllRead(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	marked, err := h.service.MarkAllRead(c.Request.Context(), principal.UserID)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.MarkNotificationsReadResponse{Marked: marked, Unread: 0})
}

func (h *NotificationHandler) writeError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, notificationsvc.ErrInvalidNotification):
		status = http.StatusBadRequest
	case errors.Is(err, notificationsvc.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, notificationsvc.ErrNotFound):
		status = http.StatusNotFound
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

func toNotificationResponse(notification domain.Notification) dto.NotificationResponse {
	return dto.NotificationResponse{
		NotificationID: notification.NotificationID,
		Kind:           notification.Kind,
		Title:          notification.Title,
		Body:           notification.Body,
		ResourceType:   notification.ResourceType,
		ResourceID:     notification.ResourceID,
		Read:           notification.Read,
		ReadAt:         notification.ReadAt,
		CreatedAt:      notification.CreatedAt,
	}
}
