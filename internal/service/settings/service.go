// Package settings holds the operational limits an admin can change without a
// redeploy.
package settings

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	"vngrocery/internal/service/audit"
)

var ErrInvalidSettings = errors.New("invalid settings")

// Auditor is the part of the audit service this package needs.
type Auditor interface {
	Log(ctx context.Context, input audit.Input) error
}

type Service struct {
	repo  repository.SettingsRepository
	audit Auditor
	now   func() time.Time
}

func NewService(repo repository.SettingsRepository, auditor Auditor) *Service {
	return &Service{repo: repo, audit: auditor, now: time.Now}
}

func (s *Service) Get(ctx context.Context) (domain.RuntimeSettings, error) {
	return s.repo.Get(ctx)
}

type UpdateInput struct {
	ActorUserID            string
	FreshnessReportPerHour int
	BuyerCheckPerHour      int
	RateLimitWindowMinutes int
	ScoreToleranceAI       float64
	ReviewBatchSize        int
	ReviewMaxRetry         int
	PriceAlertPercent      float64
}

// Update replaces the settings document and records who changed what.
//
// Raising a rate limit is an operational decision with consequences for every
// record created afterwards, so it goes through the same signed event log as a
// product edit rather than being a silent config tweak.
func (s *Service) Update(ctx context.Context, input UpdateInput) (domain.RuntimeSettings, error) {
	actor := strings.TrimSpace(input.ActorUserID)
	if actor == "" {
		return domain.RuntimeSettings{}, fmt.Errorf("%w: actorUserId is required", ErrInvalidSettings)
	}
	// Fields added after the first release fall back to their defaults when a
	// client omits them, instead of failing the whole update: an admin bundle
	// built before they existed must still be able to save the limits it does
	// know about, and 0 there means "not sent" rather than "unlimited".
	defaults := domain.DefaultRuntimeSettings()
	if input.ScoreToleranceAI == 0 {
		input.ScoreToleranceAI = defaults.ScoreToleranceAI
	}
	if input.ReviewBatchSize == 0 {
		input.ReviewBatchSize = defaults.ReviewBatchSize
	}
	if input.ReviewMaxRetry == 0 {
		input.ReviewMaxRetry = defaults.ReviewMaxRetry
	}
	if input.PriceAlertPercent == 0 {
		input.PriceAlertPercent = defaults.PriceAlertPercent
	}
	for label, value := range map[string]int{
		"freshnessReportPerHour": input.FreshnessReportPerHour,
		"buyerCheckPerHour":      input.BuyerCheckPerHour,
		"rateLimitWindowMinutes": input.RateLimitWindowMinutes,
		"reviewBatchSize":        input.ReviewBatchSize,
		"reviewMaxRetry":         input.ReviewMaxRetry,
	} {
		if value <= 0 {
			return domain.RuntimeSettings{}, fmt.Errorf("%w: %s must be greater than 0", ErrInvalidSettings, label)
		}
	}
	// Rejected rather than clamped: a tolerance of 10 on a 0-10 scale would
	// verify every report regardless of what the server scored, and silently
	// accepting it would stamp "checked" on numbers nothing agreed with.
	if input.ScoreToleranceAI <= 0 || input.ScoreToleranceAI > 10 {
		return domain.RuntimeSettings{}, fmt.Errorf("%w: scoreToleranceAi must be greater than 0 and at most 10", ErrInvalidSettings)
	}
	// Over 100 the flag could never fire on a cheap price, since nothing can be
	// more than 100 percent below an average.
	if input.PriceAlertPercent <= 0 || input.PriceAlertPercent > 100 {
		return domain.RuntimeSettings{}, fmt.Errorf("%w: priceAlertPercent must be greater than 0 and at most 100", ErrInvalidSettings)
	}

	before, err := s.repo.Get(ctx)
	if err != nil {
		return domain.RuntimeSettings{}, err
	}

	after := domain.RuntimeSettings{
		ID:                     domain.RuntimeSettingsID,
		FreshnessReportPerHour: input.FreshnessReportPerHour,
		BuyerCheckPerHour:      input.BuyerCheckPerHour,
		RateLimitWindowMinutes: input.RateLimitWindowMinutes,
		ScoreToleranceAI:       input.ScoreToleranceAI,
		ReviewBatchSize:        input.ReviewBatchSize,
		ReviewMaxRetry:         input.ReviewMaxRetry,
		PriceAlertPercent:      input.PriceAlertPercent,
		Version:                before.Version + 1,
		UpdatedByUserID:        actor,
		UpdatedAt:              s.now().UTC(),
	}

	// Signed before it is stored, not after: a save that succeeded while the
	// event failed would leave a limit in force that the record cannot explain.
	if s.audit != nil {
		if err := s.audit.Log(ctx, audit.Input{
			ActorUserID:     actor,
			ResourceType:    "runtime_settings",
			ResourceID:      domain.RuntimeSettingsID,
			ResourceVersion: after.Version,
			Action:          "settings.update",
			Status:          "succeeded",
			Payload:         audit.MutationPayload{Before: before, After: after},
		}); err != nil {
			return domain.RuntimeSettings{}, err
		}
	}
	if err := s.repo.Save(ctx, after); err != nil {
		return domain.RuntimeSettings{}, err
	}
	return after, nil
}
