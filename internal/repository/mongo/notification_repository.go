package mongo

import (
	"context"
	"sort"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"vngrocery/internal/domain"
)

type NotificationRepository struct{ collection *mongo.Collection }

func NewNotificationRepository(db *mongo.Database) *NotificationRepository {
	return &NotificationRepository{collection: db.Collection(notificationsCollection)}
}

func (r *NotificationRepository) Save(ctx context.Context, notification domain.Notification) error {
	return saveByID(ctx, r.collection, notification.NotificationID, notification)
}

func (r *NotificationRepository) GetByID(ctx context.Context, notificationID string) (domain.Notification, error) {
	return getByID[domain.Notification](ctx, r.collection, notificationID)
}

// ListByUserID returns one person's notifications, newest first.
//
// Sorted and capped in Go rather than in the query, like the other list reads
// here: the collection is small per user and a find with sort would need an
// index this deployment does not create.
func (r *NotificationRepository) ListByUserID(ctx context.Context, userID string, limit int) ([]domain.Notification, error) {
	items, err := listDocuments[domain.Notification](ctx, r.collection, bson.M{"userId": userID})
	if err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}
