package domain

import "time"

// RuntimeSettingsID is the only document in the settings collection.
//
// A single fixed row rather than a general key/value config store: the values
// below are the ones an operator has a reason to change while the stack is
// running, and a typed struct keeps them checkable at compile time.
const RuntimeSettingsID = "runtime"

// Defaults match the constants these settings replaced, so turning the feature
// on changes no behaviour until someone deliberately edits a value.
const (
	DefaultFreshnessReportPerHour = 10
	DefaultBuyerCheckPerHour      = 10
	DefaultRateLimitWindowMinutes = 60

	// DefaultScoreToleranceAI is how far apart the reporter's score and the
	// server's re-score may be, on the 0-10 scale, before the report is
	// disputed. Two points is wide enough that honest disagreement over a
	// borderline bunch of greens does not get anyone rejected, and narrow
	// enough that calling wilted produce a 9 does.
	DefaultScoreToleranceAI = 2.0

	// DefaultReviewBatchSize is how many pending reports one worker tick takes.
	DefaultReviewBatchSize = 25

	// DefaultReviewMaxRetry is how many times scoring may error on one report
	// before it is parked as failed instead of being retried forever.
	DefaultReviewMaxRetry = 3

	// DefaultPriceAlertPercent is how far a shop's price may sit from the
	// average of every shop selling the same produce before the comparison
	// flags it. Twenty percent is wide enough to cover grade and packaging
	// differences between two honest sellers of the same vegetable.
	DefaultPriceAlertPercent = 20.0
)

// RuntimeSettings holds operational limits that can be changed without a
// redeploy.
//
// Every change is written to the signed event log like any other mutation:
// raising a rate limit is an operational decision with consequences, so who
// changed it, when, and from what has to be traceable.
type RuntimeSettings struct {
	ID string `firestore:"id"`

	// Per user, per window. Zero or negative means "fall back to the default"
	// rather than "no requests allowed" - a mistyped 0 should not lock every
	// buyer out of the feature.
	FreshnessReportPerHour int `firestore:"freshnessReportPerHour"`
	BuyerCheckPerHour      int `firestore:"buyerCheckPerHour"`

	// The window both limits are counted over.
	RateLimitWindowMinutes int `firestore:"rateLimitWindowMinutes"`

	// ScoreToleranceAI is the allowed gap, on the 0-10 scale, between the score
	// a reporter submitted and the one the server produced for the same image.
	// A knob rather than a constant because the right value depends on how well
	// the scoring provider actually performs on Vietnamese produce, which is
	// something only running it reveals.
	ScoreToleranceAI float64 `firestore:"scoreToleranceAi"`

	// How the review queue is drained. Batch size trades latency against load;
	// max retry stops a permanently unreadable image from being scored forever.
	ReviewBatchSize int `firestore:"reviewBatchSize"`
	ReviewMaxRetry  int `firestore:"reviewMaxRetry"`

	// PriceAlertPercent is the deviation from the cross-shop average at which
	// the price comparison flags an offer. A knob because what counts as an
	// unusual price differs between a kilo of rice and a jar of honey, and
	// because the number ends up in front of buyers.
	PriceAlertPercent float64 `firestore:"priceAlertPercent"`

	// Counts from 1 on the first save. The event log refuses a resourceVersion
	// of 0, and without it a settings change was being written unsigned.
	Version int `firestore:"version"`

	UpdatedByUserID string    `firestore:"updatedByUserId"`
	UpdatedAt       time.Time `firestore:"updatedAt"`
}

// DefaultRuntimeSettings is what the system runs on before an admin has saved
// anything, and what a field falls back to when it holds a value that cannot
// be honoured.
func DefaultRuntimeSettings() RuntimeSettings {
	return RuntimeSettings{
		ID:                     RuntimeSettingsID,
		FreshnessReportPerHour: DefaultFreshnessReportPerHour,
		BuyerCheckPerHour:      DefaultBuyerCheckPerHour,
		RateLimitWindowMinutes: DefaultRateLimitWindowMinutes,
		ScoreToleranceAI:       DefaultScoreToleranceAI,
		ReviewBatchSize:        DefaultReviewBatchSize,
		ReviewMaxRetry:         DefaultReviewMaxRetry,
		PriceAlertPercent:      DefaultPriceAlertPercent,
	}
}

// Normalized returns a copy with unusable values replaced by their defaults.
//
// Applied on read rather than only on write: a document saved by an older
// build, or edited straight in the database, must not be able to take the
// feature down.
func (s RuntimeSettings) Normalized() RuntimeSettings {
	defaults := DefaultRuntimeSettings()
	s.ID = RuntimeSettingsID
	if s.FreshnessReportPerHour <= 0 {
		s.FreshnessReportPerHour = defaults.FreshnessReportPerHour
	}
	if s.BuyerCheckPerHour <= 0 {
		s.BuyerCheckPerHour = defaults.BuyerCheckPerHour
	}
	if s.RateLimitWindowMinutes <= 0 {
		s.RateLimitWindowMinutes = defaults.RateLimitWindowMinutes
	}
	// A tolerance above the scale would verify every report no matter how far
	// off, which is worse than having no check at all: it would stamp
	// "đã đối chứng" on numbers nothing agreed with.
	if s.ScoreToleranceAI <= 0 || s.ScoreToleranceAI > 10 {
		s.ScoreToleranceAI = defaults.ScoreToleranceAI
	}
	if s.ReviewBatchSize <= 0 {
		s.ReviewBatchSize = defaults.ReviewBatchSize
	}
	if s.ReviewMaxRetry <= 0 {
		s.ReviewMaxRetry = defaults.ReviewMaxRetry
	}
	// Above 100 the flag could never fire below the average, since a price
	// cannot be more than 100% under one.
	if s.PriceAlertPercent <= 0 || s.PriceAlertPercent > 100 {
		s.PriceAlertPercent = defaults.PriceAlertPercent
	}
	return s
}

// RateLimitWindow is the window as a duration, ready to subtract from now.
func (s RuntimeSettings) RateLimitWindow() time.Duration {
	return time.Duration(s.Normalized().RateLimitWindowMinutes) * time.Minute
}
