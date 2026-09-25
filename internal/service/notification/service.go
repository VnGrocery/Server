// Package notification delivers the short messages that tell someone an
// admin, a worker or another reader acted on something of theirs.
//
// The transport is the same in-process pattern the rest of the server uses:
// the message is written to its collection when the action commits, and the
// owner's client picks it up on its next read. There is no external broker.
package notification

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
)

var (
	ErrInvalidNotification = errors.New("invalid notification")
	ErrNotFound            = errors.New("notification not found")
	ErrForbidden           = errors.New("forbidden")
)

// defaultLimit caps an unbounded list read. A person who has never opened the
// screen still gets a page they can render rather than every message ever
// written for them.
const defaultLimit = 50

type Service struct {
	repo repository.NotificationRepository
	now  func() time.Time
}

func NewService(repo repository.NotificationRepository) *Service {
	return &Service{repo: repo, now: time.Now}
}

type CreateInput struct {
	UserID       string
	Kind         string
	Title        string
	Body         string
	ResourceType string
	ResourceID   string
}

// Create writes one message.
//
// Called from the services that already finished their own work, so a failure
// here must not undo theirs: callers log the error and carry on. A person who
// misses a notification can still see the change on the record itself.
func (s *Service) Create(ctx context.Context, input CreateInput) (domain.Notification, error) {
	userID := strings.TrimSpace(input.UserID)
	if userID == "" {
		return domain.Notification{}, fmt.Errorf("%w: userId is required", ErrInvalidNotification)
	}
	kind := strings.TrimSpace(input.Kind)
	if kind == "" {
		return domain.Notification{}, fmt.Errorf("%w: kind is required", ErrInvalidNotification)
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return domain.Notification{}, fmt.Errorf("%w: title is required", ErrInvalidNotification)
	}

	notification := domain.Notification{
		NotificationID: uuid.NewString(),
		UserID:         userID,
		Kind:           kind,
		Title:          title,
		Body:           strings.TrimSpace(input.Body),
		ResourceType:   strings.TrimSpace(input.ResourceType),
		ResourceID:     strings.TrimSpace(input.ResourceID),
		CreatedAt:      s.now().UTC(),
	}
	if err := s.repo.Save(ctx, notification); err != nil {
		return domain.Notification{}, err
	}
	return notification, nil
}

// List returns one person's messages newest first, with the unread count so a
// client can draw its badge without a second request.
func (s *Service) List(ctx context.Context, userID string, limit int) ([]domain.Notification, int, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, 0, fmt.Errorf("%w: userId is required", ErrInvalidNotification)
	}
	if limit <= 0 || limit > defaultLimit {
		limit = defaultLimit
	}

	// Unread is counted over everything, not over the page: a badge that only
	// counts the newest 50 would stop growing for someone who never reads them.
	all, err := s.repo.ListByUserID(ctx, userID, 0)
	if err != nil {
		return nil, 0, err
	}
	unread := 0
	for _, item := range all {
		if !item.Read {
			unread++
		}
	}
	if len(all) > limit {
		all = all[:limit]
	}
	return all, unread, nil
}

// MarkRead marks one message read. Marking an already-read message read again
// is not an error and does not move readAt: the first time it was seen is the
// interesting one.
func (s *Service) MarkRead(ctx context.Context, userID, notificationID string) (domain.Notification, error) {
	notification, err := s.repo.GetByID(ctx, strings.TrimSpace(notificationID))
	if err != nil || notification.NotificationID == "" {
		return domain.Notification{}, ErrNotFound
	}
	if notification.UserID != strings.TrimSpace(userID) {
		// Not ErrNotFound: the caller is authenticated and the id is real, so
		// saying "forbidden" tells them the truth without revealing content.
		return domain.Notification{}, ErrForbidden
	}
	if notification.Read {
		return notification, nil
	}

	readAt := s.now().UTC()
	notification.Read = true
	notification.ReadAt = &readAt
	if err := s.repo.Save(ctx, notification); err != nil {
		return domain.Notification{}, err
	}
	return notification, nil
}

// MarkAllRead clears the badge and reports how many messages it covered.
func (s *Service) MarkAllRead(ctx context.Context, userID string) (int, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return 0, fmt.Errorf("%w: userId is required", ErrInvalidNotification)
	}
	items, err := s.repo.ListByUserID(ctx, userID, 0)
	if err != nil {
		return 0, err
	}

	readAt := s.now().UTC()
	marked := 0
	for _, item := range items {
		if item.Read {
			continue
		}
		item.Read = true
		item.ReadAt = &readAt
		if err := s.repo.Save(ctx, item); err != nil {
			return marked, err
		}
		marked++
	}
	return marked, nil
}

// Notifier is the one method the services that raise messages need. They hold
// it instead of *Service so a test can watch what was raised without a store,
// and a nil one means the server runs with notifications off.
type Notifier interface {
	Create(ctx context.Context, input CreateInput) (domain.Notification, error)
}

// Notify raises a message and reports the failure to the log instead of to the
// caller. The action that triggered it has already committed; refusing to
// return from a product review because the mailbox write failed would undo
// real work over a message the person can still find on the record itself.
func Notify(ctx context.Context, notifier Notifier, input CreateInput) {
	if notifier == nil {
		return
	}
	if _, err := notifier.Create(ctx, input); err != nil {
		log.Printf("notify %s for %s failed: %v", input.Kind, input.UserID, err)
	}
}
