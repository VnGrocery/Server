package dto

import "time"

type NotificationResponse struct {
	NotificationID string     `json:"notificationId"`
	Kind           string     `json:"kind"`
	Title          string     `json:"title"`
	Body           string     `json:"body,omitempty"`
	ResourceType   string     `json:"resourceType,omitempty"`
	ResourceID     string     `json:"resourceId,omitempty"`
	Read           bool       `json:"read"`
	ReadAt         *time.Time `json:"readAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
}

type NotificationListResponse struct {
	Items []NotificationResponse `json:"items"`

	// Unread counts every message, not only the ones on this page, so a badge
	// stays right for someone who has let hundreds pile up.
	Unread int `json:"unread"`
}

type MarkNotificationsReadResponse struct {
	Marked int `json:"marked"`
	Unread int `json:"unread"`
}
