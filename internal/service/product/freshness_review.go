package product

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"math"
	"time"

	"vngrocery/internal/domain"
	"vngrocery/internal/service/audit"
	visionservice "vngrocery/internal/service/vision"
)

// The review queue. A submitted freshness score is a claim, not evidence: the
// reporter chose the number, and on Mode 2 a model on the reporter's own phone
// chose it, which the server cannot tell apart from a typed-in value. So every
// report is re-scored here from the stored image before anything is published or
// anchored.
//
// A queue rather than an inline check on the request: scoring an image takes
// seconds and can fail, and making the reporter wait for it would either block
// the submission or throw the report away when the provider is down.

// maxReviewImageBytes matches the cap the vision service applies to uploads, so
// an image that was accepted on the way in cannot be too large on the way back.
const maxReviewImageBytes = 10 << 20

// ImageFetcher reads a stored image back by CID.
type ImageFetcher interface {
	FetchBytes(ctx context.Context, cid string, limit int64) ([]byte, error)
}

// FreshnessAnchorer marks a verified report as owing a chain anchor. Only the
// marking happens here; the integrity worker does the committing.
type FreshnessAnchorer interface {
	PrepareFreshnessReport(report domain.ProductFreshnessReport) (domain.ProductFreshnessReport, error)
}

// SetFreshnessReviewDeps supplies what the review queue needs. Left unset, the
// queue does nothing rather than half-reviewing: a deployment without an image
// store or a scorer has no way to form a second opinion, and marking reports
// verified on that basis would be a lie.
func (s *Service) SetFreshnessReviewDeps(images ImageFetcher, scorer visionservice.ImageScorer, anchorer FreshnessAnchorer) {
	s.images = images
	s.scorer = scorer
	s.anchorer = anchorer
}

// StartFreshnessReviewWorker drains the queue on a ticker.
//
// Same shape as the integrity anchor worker: a ticker over a status field, not a
// message broker. The queue depth is bounded by the per-user submission limit,
// so there is nothing here a broker would buy that a status column does not.
func (s *Service) StartFreshnessReviewWorker(ctx context.Context, interval time.Duration) {
	if s == nil || s.reports == nil || s.images == nil || s.scorer == nil {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Second
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if err := s.ProcessPendingFreshnessReviews(ctx, 0); err != nil {
				log.Printf("freshness review worker failed: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// ProcessPendingFreshnessReviews re-scores one batch of pending reports.
//
// limit of 0 means "use the configured batch size", which is how the worker
// calls it: an admin raising ReviewBatchSize takes effect on the next tick
// without a restart.
func (s *Service) ProcessPendingFreshnessReviews(ctx context.Context, limit int) error {
	if s.reports == nil || s.images == nil || s.scorer == nil {
		return nil
	}
	settings := s.runtimeSettings(ctx)
	if limit <= 0 {
		limit = settings.ReviewBatchSize
	}

	pending, err := s.reports.ListByReviewStatus(ctx, domain.FreshnessReviewPending, limit)
	if err != nil {
		return err
	}
	for _, report := range pending {
		if err := s.reviewFreshnessReport(ctx, report, settings); err != nil {
			// One unreadable image must not stop the rest of the batch. The
			// failure is recorded on the row it belongs to by reviewFreshnessReport
			// itself; this log is for the operator watching the queue.
			log.Printf("freshness review failed for report %s: %v", report.ReportID, err)
		}
	}
	return nil
}

func (s *Service) reviewFreshnessReport(ctx context.Context, report domain.ProductFreshnessReport, settings domain.RuntimeSettings) error {
	before := report
	report.ReviewAttempts++
	now := s.now().UTC()

	result, scoreErr := s.rescore(ctx, report)
	if scoreErr != nil {
		// An empty CID can never succeed, so it is parked at once instead of
		// burning the retry budget on an image that does not exist.
		exhausted := report.ImageCID == "" || report.ReviewAttempts >= settings.ReviewMaxRetry
		report.ReviewNote = truncateNote(scoreErr.Error())
		report.UpdatedAt = now
		if !exhausted {
			// Stays pending: the next tick tries again. Saved without an event
			// because nothing was decided - only an attempt was spent.
			return s.reports.Save(ctx, report)
		}
		report.ReviewStatus = domain.FreshnessReviewFailed
		report.ReviewedAt = &now
		return s.commitReview(ctx, before, report)
	}

	report.AIScore = result.Score
	report.AICategory = result.Category
	report.AIConfidence = result.Confidence
	report.ReviewedAt = &now
	report.UpdatedAt = now

	gap := math.Abs(report.Score - result.Score)
	if gap <= settings.ScoreToleranceAI {
		report.ReviewStatus = domain.FreshnessReviewVerified
		report.ReviewNote = fmt.Sprintf("Điểm người gửi %.1f, điểm máy đối chứng %.1f, lệch %.1f trong ngưỡng %.1f.", report.Score, result.Score, gap, settings.ScoreToleranceAI)
		report.Version = before.Version + 1
		if s.anchorer != nil {
			prepared, err := s.anchorer.PrepareFreshnessReport(report)
			if err != nil {
				return err
			}
			report = prepared
		}
	} else {
		// Kept, not deleted. A report thrown away leaves no trace of the claim,
		// and how far off a reporter scores is exactly what an admin needs.
		report.ReviewStatus = domain.FreshnessReviewDisputed
		report.ReviewNote = fmt.Sprintf("Điểm người gửi %.1f, điểm máy đối chứng %.1f, lệch %.1f vượt ngưỡng %.1f.", report.Score, result.Score, gap, settings.ScoreToleranceAI)
	}
	return s.commitReview(ctx, before, report)
}

// rescore reads the stored image back and scores it here, on the server.
func (s *Service) rescore(ctx context.Context, report domain.ProductFreshnessReport) (visionservice.ScoreResult, error) {
	if report.ImageCID == "" {
		return visionservice.ScoreResult{}, fmt.Errorf("report has no imageCid to re-score")
	}
	data, err := s.images.FetchBytes(ctx, report.ImageCID, maxReviewImageBytes)
	if err != nil {
		return visionservice.ScoreResult{}, err
	}
	// Through the vision service rather than straight to the provider: that is
	// where the content-type check and the 0-10 range check live, and a provider
	// returning nonsense has to fail here too.
	return s.scorer.Score(ctx, visionservice.ImageInput{
		Filename: report.ReportID,
		Size:     int64(len(data)),
		Content:  bytes.NewReader(data),
	})
}

// commitReview writes the verdict to the event log, then stores it.
//
// Signed first, like every other mutation: a saved verdict whose event failed
// would be a review nobody can account for. The actor is the reporter because
// that is whose record this is - the convention the integrity mismatch events
// already follow - and the action name is what says the server decided it.
//
// ponytail: a broken event log parks the report in pending forever rather than
// losing the verdict. Bounded retry here would need somewhere to put the reason,
// which is the audit log that is down; an operator sees the queue stop draining.
func (s *Service) commitReview(ctx context.Context, before, after domain.ProductFreshnessReport) error {
	if after.Version <= before.Version {
		after.Version = before.Version + 1
	}
	if err := s.logReportMutation(ctx, after.ReporterUserID, after.ReportID, after.Version, "product_freshness_report.reviewed", audit.MutationPayload{Before: before, After: after}, after.ReviewStatus); err != nil {
		return err
	}
	return s.reports.Save(ctx, after)
}

// truncateNote keeps a provider error from filling the document. 400 runes
// is enough for a cause and short enough that a listing stays readable without
// splitting multibyte UTF-8 characters.
func truncateNote(note string) string {
	const limit = 400
	runes := []rune(note)
	if len(runes) <= limit {
		return note
	}
	return string(runes[:limit]) + "…"
}
