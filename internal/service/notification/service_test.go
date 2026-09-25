package notification

import (
	"context"
	"errors"
	"testing"
	"time"

	"vngrocery/internal/domain"
)

type repoStub struct {
	items    map[string]domain.Notification
	saveFail error
}

func newRepoStub() *repoStub { return &repoStub{items: map[string]domain.Notification{}} }

func (r *repoStub) Save(_ context.Context, notification domain.Notification) error {
	if r.saveFail != nil {
		return r.saveFail
	}
	r.items[notification.NotificationID] = notification
	return nil
}

func (r *repoStub) GetByID(_ context.Context, notificationID string) (domain.Notification, error) {
	item, ok := r.items[notificationID]
	if !ok {
		return domain.Notification{}, errors.New("not found")
	}
	return item, nil
}

func (r *repoStub) ListByUserID(_ context.Context, userID string, limit int) ([]domain.Notification, error) {
	var out []domain.Notification
	for _, item := range r.items {
		if item.UserID == userID {
			out = append(out, item)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func newTestService(repo *repoStub) *Service {
	service := NewService(repo)
	service.now = func() time.Time { return time.Date(2026, 9, 26, 8, 0, 0, 0, time.UTC) }
	return service
}

func TestUnreadCountsEverythingNotOnlyTheRequestedPage(t *testing.T) {
	repo := newRepoStub()
	service := newTestService(repo)
	for i := 0; i < 5; i++ {
		if _, err := service.Create(context.Background(), CreateInput{
			UserID: "seller-1",
			Kind:   domain.NotificationShopModerated,
			Title:  "Cửa hàng đã được duyệt",
		}); err != nil {
			t.Fatalf("create: %v", err)
		}
	}

	items, unread, err := service.List(context.Background(), "seller-1", 2)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("page size = %d, want 2", len(items))
	}
	if unread != 5 {
		t.Fatalf("unread = %d, want 5 - the badge must count past the page", unread)
	}
}

func TestMarkReadRefusesSomeoneElsesMessage(t *testing.T) {
	repo := newRepoStub()
	service := newTestService(repo)
	created, err := service.Create(context.Background(), CreateInput{
		UserID: "seller-1",
		Kind:   domain.NotificationCertificationReviewed,
		Title:  "Chứng nhận đã được duyệt",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if _, err := service.MarkRead(context.Background(), "seller-2", created.NotificationID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
	if repo.items[created.NotificationID].Read {
		t.Fatal("a stranger's request marked the message read")
	}
}

func TestMarkReadKeepsTheFirstReadTime(t *testing.T) {
	repo := newRepoStub()
	service := newTestService(repo)
	created, _ := service.Create(context.Background(), CreateInput{
		UserID: "buyer-1",
		Kind:   domain.NotificationCommentReplied,
		Title:  "Cửa hàng đã trả lời",
	})

	first, err := service.MarkRead(context.Background(), "buyer-1", created.NotificationID)
	if err != nil {
		t.Fatalf("mark read: %v", err)
	}
	service.now = func() time.Time { return time.Date(2026, 9, 27, 8, 0, 0, 0, time.UTC) }
	again, err := service.MarkRead(context.Background(), "buyer-1", created.NotificationID)
	if err != nil {
		t.Fatalf("mark read again: %v", err)
	}
	if !again.ReadAt.Equal(*first.ReadAt) {
		t.Fatalf("readAt moved from %s to %s", first.ReadAt, again.ReadAt)
	}
}

func TestMarkAllReadReportsWhatItCovered(t *testing.T) {
	repo := newRepoStub()
	service := newTestService(repo)
	for i := 0; i < 3; i++ {
		service.Create(context.Background(), CreateInput{UserID: "seller-1", Kind: "x", Title: "t"})
	}
	service.Create(context.Background(), CreateInput{UserID: "seller-2", Kind: "x", Title: "t"})

	marked, err := service.MarkAllRead(context.Background(), "seller-1")
	if err != nil {
		t.Fatalf("mark all: %v", err)
	}
	if marked != 3 {
		t.Fatalf("marked = %d, want 3", marked)
	}
	for _, item := range repo.items {
		if item.UserID == "seller-2" && item.Read {
			t.Fatal("another person's messages were marked read")
		}
	}

	// Nothing left to mark, so a second call reports zero rather than
	// re-stamping everything with a later time.
	if marked, _ := service.MarkAllRead(context.Background(), "seller-1"); marked != 0 {
		t.Fatalf("second pass marked = %d, want 0", marked)
	}
}

func TestNotifyDoesNotPanicWithoutANotifier(t *testing.T) {
	// The services hold a nil Notifier when notifications are off; the call
	// site must stay a no-op rather than taking the action down with it.
	Notify(context.Background(), nil, CreateInput{UserID: "seller-1", Kind: "x", Title: "t"})
}

func TestCreateRejectsAMessageWithNoOwner(t *testing.T) {
	service := newTestService(newRepoStub())
	if _, err := service.Create(context.Background(), CreateInput{Kind: "x", Title: "t"}); !errors.Is(err, ErrInvalidNotification) {
		t.Fatalf("err = %v, want ErrInvalidNotification", err)
	}
}
