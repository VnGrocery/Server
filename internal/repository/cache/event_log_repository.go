package cache

import (
	"context"
	"log"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	cachepkg "vngrocery/pkg/cache"
)

const eventLogNamespace = "event_logs"

type EventLogRepository struct {
	base  repository.EventLogRepository
	cache *cachepkg.Store
}

func NewEventLogRepository(base repository.EventLogRepository, cache *cachepkg.Store) *EventLogRepository {
	return &EventLogRepository{base: base, cache: cache}
}

func (r *EventLogRepository) Save(ctx context.Context, event domain.EventLog) error {
	if err := r.base.Save(ctx, event); err != nil {
		return err
	}
	if !r.cacheEnabled() {
		return nil
	}
	if err := r.cache.BumpVersion(ctx, eventLogNamespace); err != nil {
		log.Printf("[warn] cache bump failed for %s (fail-open): %v", eventLogNamespace, err)
	}
	return nil
}

func (r *EventLogRepository) GetByID(ctx context.Context, eventID string) (domain.EventLog, error) {
	if cachepkg.ShouldBypass(ctx) || !r.cacheEnabled() {
		return r.base.GetByID(ctx, eventID)
	}
	version, key, err := r.keyWithVersion(ctx, "id:"+eventID)
	if err == nil {
		var cached domain.EventLog
		if hit, getErr := r.cache.GetJSON(ctx, key, &cached); getErr == nil && hit {
			return cached, nil
		}
	}

	item, err := r.base.GetByID(ctx, eventID)
	if err != nil {
		return domain.EventLog{}, err
	}
	if key != "" {
		_ = r.cache.SetJSON(ctx, r.cache.BuildKey(eventLogNamespace, version, "id:"+eventID), item)
	}
	return item, nil
}

// GetLatestByResource always bypasses cache so concurrent signed audit chain
// writes never read a stale chain head and fork the hash sequence.
func (r *EventLogRepository) GetLatestByResource(ctx context.Context, resourceType, resourceID string) (domain.EventLog, error) {
	return r.base.GetLatestByResource(ctx, resourceType, resourceID)
}

func (r *EventLogRepository) List(ctx context.Context, filter repository.EventLogListFilter) ([]domain.EventLog, error) {
	if cachepkg.ShouldBypass(ctx) || !r.cacheEnabled() {
		return r.base.List(ctx, filter)
	}
	suffix, err := buildSuffix(filter)
	if err != nil {
		return r.base.List(ctx, filter)
	}
	version, key, err := r.keyWithVersion(ctx, "list:"+suffix)
	if err == nil {
		var cached []domain.EventLog
		if hit, getErr := r.cache.GetJSON(ctx, key, &cached); getErr == nil && hit {
			return cached, nil
		}
	}

	items, err := r.base.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	if key != "" {
		_ = r.cache.SetJSON(ctx, r.cache.BuildKey(eventLogNamespace, version, "list:"+suffix), items)
	}
	return items, nil
}

func (r *EventLogRepository) keyWithVersion(ctx context.Context, suffix string) (int64, string, error) {
	if !r.cacheEnabled() {
		return 0, "", nil
	}
	version, err := r.cache.Version(ctx, eventLogNamespace)
	if err != nil {
		return 0, "", err
	}
	return version, r.cache.BuildKey(eventLogNamespace, version, suffix), nil
}

func (r *EventLogRepository) cacheEnabled() bool {
	return r.cache != nil && r.cache.IsEnabled()
}
