package domain

import "time"

// Notification kinds, named after what happened rather than after the screen
// that shows them, so adding a screen does not require a new kind.
const (
	NotificationCertificationReviewed = "certification.reviewed"
	NotificationFreshnessReviewed     = "freshness.reviewed"
	NotificationShopModerated         = "shop.moderated"
	NotificationProductModerated      = "product.moderated"
	NotificationCommentModerated      = "comment.moderated"
	NotificationCommentReplied        = "comment.replied"
)

// Notification is one message waiting for a person to read.
//
// Deliberately not part of the signed event log: an event records that a
// certificate was rejected, and this records that its seller was told. Losing
// a notification loses nothing that cannot be rebuilt from the events, which
// is why it is the one collection here that is not anchored.
type Notification struct {
	NotificationID string `firestore:"notificationId"`

	// UserID is who this is for. There is no broadcast notification: a message
	// with no owner has nowhere to be marked read.
	UserID string `firestore:"userId"`

	Kind  string `firestore:"kind"`
	Title string `firestore:"title"`
	Body  string `firestore:"body"`

	// What the message is about, so a client can route a tap to the right
	// screen without parsing the body text.
	ResourceType string `firestore:"resourceType"`
	ResourceID   string `firestore:"resourceId"`

	Read      bool       `firestore:"read"`
	ReadAt    *time.Time `firestore:"readAt"`
	CreatedAt time.Time  `firestore:"createdAt"`
}
