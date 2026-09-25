package product

import (
	"context"
	"errors"
	"testing"

	"vngrocery/internal/domain"
	"vngrocery/internal/service/integrity"
	visionservice "vngrocery/internal/service/vision"
)

type imageFetcherStub struct {
	data []byte
	err  error
}

func (f imageFetcherStub) FetchBytes(ctx context.Context, cid string, limit int64) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.data, nil
}

type scorerStub struct {
	result visionservice.ScoreResult
	err    error
}

func (s scorerStub) Score(ctx context.Context, input visionservice.ImageInput) (visionservice.ScoreResult, error) {
	if s.err != nil {
		return visionservice.ScoreResult{}, s.err
	}
	return s.result, nil
}

type settingsReaderStub struct {
	settings domain.RuntimeSettings
}

func (s settingsReaderStub) Get(ctx context.Context) (domain.RuntimeSettings, error) {
	return s.settings.Normalized(), nil
}

// reviewFixture wires a service whose queue holds one pending report and
// captures whatever the review writes back.
func reviewFixture(t *testing.T, report domain.ProductFreshnessReport, fetcher ImageFetcher, scorer visionservice.ImageScorer) (*Service, *domain.ProductFreshnessReport) {
	t.Helper()
	var saved domain.ProductFreshnessReport
	reports := productFreshnessReportRepositoryStub{
		listByReviewStatus: func(ctx context.Context, reviewStatus string, limit int) ([]domain.ProductFreshnessReport, error) {
			if reviewStatus != domain.FreshnessReviewPending {
				return nil, nil
			}
			return []domain.ProductFreshnessReport{report}, nil
		},
		save: func(ctx context.Context, r domain.ProductFreshnessReport) error {
			saved = r
			return nil
		},
	}
	// nil audit logger: the event log has its own tests, and a signing key is not
	// what this one is checking.
	service := NewService(productRepositoryStub{}, reports, shopRepositoryStub{}, userRepositoryStub{}, nil)
	service.SetSettings(settingsReaderStub{settings: domain.RuntimeSettings{ScoreToleranceAI: 2, ReviewBatchSize: 10, ReviewMaxRetry: 2}})
	// The real integrity service stands in for the anchorer so the test proves
	// a verified report is actually accepted for anchoring, not just that some
	// stub was called.
	service.SetFreshnessReviewDeps(fetcher, scorer, integrity.NewService(nil, nil, nil))
	return service, &saved
}

func pendingReport(score float64) domain.ProductFreshnessReport {
	return domain.ProductFreshnessReport{
		ReportID:       "report-1",
		ProductID:      "product-1",
		ShopID:         "shop-1",
		ReporterUserID: "user-1",
		Status:         FreshnessReportStatusActive,
		ReviewStatus:   domain.FreshnessReviewPending,
		ScoreSource:    domain.FreshnessScoreSourceDevice,
		Score:          score,
		ImageCID:       "bafycid",
		Version:        1,
	}
}

func TestReviewVerifiesScoreWithinTolerance(t *testing.T) {
	service, saved := reviewFixture(t,
		pendingReport(8),
		imageFetcherStub{data: []byte("image")},
		scorerStub{result: visionservice.ScoreResult{Score: 7, Category: "estimated_vivid_produce", Confidence: 0.6}},
	)

	if err := service.ProcessPendingFreshnessReviews(context.Background(), 0); err != nil {
		t.Fatalf("ProcessPendingFreshnessReviews: %v", err)
	}
	if saved.ReviewStatus != domain.FreshnessReviewVerified {
		t.Fatalf("reviewStatus = %q, want %q (note: %s)", saved.ReviewStatus, domain.FreshnessReviewVerified, saved.ReviewNote)
	}
	if saved.AIScore != 7 || saved.AICategory != "estimated_vivid_produce" {
		t.Fatalf("server score not recorded: %+v", saved)
	}
	if saved.Score != 8 {
		t.Fatalf("reporter score was overwritten with %.1f: the claim has to survive the review", saved.Score)
	}
	if saved.ChainAnchorStatus != integrity.ChainAnchorStatusPending || saved.DataHash == "" {
		t.Fatalf("verified report was not queued for anchoring: status=%q hash=%q", saved.ChainAnchorStatus, saved.DataHash)
	}
	if saved.Version != 2 {
		t.Fatalf("version = %d, want 2", saved.Version)
	}
}

func TestReviewDisputesScoreOutsideToleranceAndDoesNotAnchor(t *testing.T) {
	service, saved := reviewFixture(t,
		pendingReport(9.5),
		imageFetcherStub{data: []byte("image")},
		scorerStub{result: visionservice.ScoreResult{Score: 3, Category: "estimated_dull_produce", Confidence: 0.5}},
	)

	if err := service.ProcessPendingFreshnessReviews(context.Background(), 0); err != nil {
		t.Fatalf("ProcessPendingFreshnessReviews: %v", err)
	}
	if saved.ReviewStatus != domain.FreshnessReviewDisputed {
		t.Fatalf("reviewStatus = %q, want %q", saved.ReviewStatus, domain.FreshnessReviewDisputed)
	}
	if saved.ChainAnchorStatus != "" || saved.DataHash != "" {
		t.Fatalf("disputed report must never reach the chain: status=%q hash=%q", saved.ChainAnchorStatus, saved.DataHash)
	}
	if saved.ReportID == "" || saved.Score != 9.5 {
		t.Fatalf("disputed report must be kept as evidence, got %+v", saved)
	}
	if saved.CountsAsEvidence() {
		t.Fatal("a disputed report must not count as evidence")
	}
}

func TestReviewRetriesThenFailsWhenImageCannotBeRead(t *testing.T) {
	report := pendingReport(8)
	// ReviewMaxRetry is 2, so the first attempt stays pending.
	service, saved := reviewFixture(t, report, imageFetcherStub{err: errors.New("gateway timeout")}, scorerStub{})
	if err := service.ProcessPendingFreshnessReviews(context.Background(), 0); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	if saved.ReviewStatus != domain.FreshnessReviewPending || saved.ReviewAttempts != 1 {
		t.Fatalf("first failure should stay pending with one attempt, got %q attempts=%d", saved.ReviewStatus, saved.ReviewAttempts)
	}
	if saved.ReviewNote == "" {
		t.Fatal("the reason has to be recorded on the row")
	}

	// Second attempt exhausts the budget.
	report.ReviewAttempts = 1
	service, saved = reviewFixture(t, report, imageFetcherStub{err: errors.New("gateway timeout")}, scorerStub{})
	if err := service.ProcessPendingFreshnessReviews(context.Background(), 0); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if saved.ReviewStatus != domain.FreshnessReviewFailed {
		t.Fatalf("reviewStatus = %q, want %q", saved.ReviewStatus, domain.FreshnessReviewFailed)
	}
	if saved.ChainAnchorStatus != "" {
		t.Fatal("a failed review must not be queued for anchoring")
	}
}

func TestReviewFailsAtOnceWhenThereIsNoImage(t *testing.T) {
	report := pendingReport(8)
	report.ImageCID = ""
	service, saved := reviewFixture(t, report, imageFetcherStub{data: []byte("image")}, scorerStub{})

	if err := service.ProcessPendingFreshnessReviews(context.Background(), 0); err != nil {
		t.Fatalf("ProcessPendingFreshnessReviews: %v", err)
	}
	if saved.ReviewStatus != domain.FreshnessReviewFailed {
		t.Fatalf("a report with no image can never be reviewed; reviewStatus = %q", saved.ReviewStatus)
	}
}
