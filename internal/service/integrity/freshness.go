package integrity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
)

// Anchoring for freshness reports. Kept beside the engagement path because it
// has the same shape - commit once, never revoke - and unlike a pledge a report
// is never re-submitted, so there is no mismatch branch to alert on.
//
// What makes this one different is the gate: only a report the server re-scored
// and agreed with is ever prepared for an anchor. A disputed report keeps its
// row as evidence and never reaches the chain, because an anchored hash is what
// the app shows as a verified figure.

type freshnessReportHashPayload struct {
	ReportID       string  `json:"reportId"`
	ProductID      string  `json:"productId"`
	ShopID         string  `json:"shopId"`
	ReporterUserID string  `json:"reporterUserId"`
	Score          float64 `json:"score"`
	AIScore        float64 `json:"aiScore"`
	Category       string  `json:"category"`
	ImageHash      string  `json:"imageHash"`
	ImageCID       string  `json:"imageCid"`
	ReviewStatus   string  `json:"reviewStatus"`
	Version        int     `json:"version"`
	CreatedAt      string  `json:"createdAt"`
}

// HashFreshnessReport covers both scores and the image they were given for.
//
// The reporter's number and the server's are both inside the hash: anchoring
// only the agreed figure would leave no on-chain trace of who claimed what, and
// the gap between the two is the part that matters when a shop disputes it.
func HashFreshnessReport(report domain.ProductFreshnessReport) (string, error) {
	raw, err := json.Marshal(freshnessReportHashPayload{
		ReportID:       strings.TrimSpace(report.ReportID),
		ProductID:      strings.TrimSpace(report.ProductID),
		ShopID:         strings.TrimSpace(report.ShopID),
		ReporterUserID: strings.TrimSpace(report.ReporterUserID),
		Score:          report.Score,
		AIScore:        report.AIScore,
		Category:       strings.TrimSpace(report.Category),
		ImageHash:      strings.TrimSpace(report.ImageHash),
		ImageCID:       strings.TrimSpace(report.ImageCID),
		ReviewStatus:   strings.TrimSpace(report.ReviewStatus),
		Version:        report.Version,
		CreatedAt:      report.CreatedAt.UTC().Truncate(time.Millisecond).Format(time.RFC3339Nano),
	})
	if err != nil {
		return "", fmt.Errorf("failed to marshal freshness report payload: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Service) SetFreshnessReportRepository(reports repository.ProductFreshnessReportRepository) {
	s.reports = reports
}

// PrepareFreshnessReport marks a verified report as owing an anchor.
//
// Refuses anything else: called on a pending or disputed report it would put an
// unchecked score in the anchor queue, and the worker downstream has no way to
// tell how the row got there.
func (s *Service) PrepareFreshnessReport(report domain.ProductFreshnessReport) (domain.ProductFreshnessReport, error) {
	if !report.CountsAsEvidence() {
		return domain.ProductFreshnessReport{}, fmt.Errorf("refusing to anchor freshness report %s with reviewStatus %q", report.ReportID, report.ReviewStatus)
	}
	hash, err := HashFreshnessReport(report)
	if err != nil {
		return domain.ProductFreshnessReport{}, err
	}

	report.DataHash = hash
	report.ChainAnchorStatus = ChainAnchorStatusPending
	report.IntegrityStatus = IntegrityStatusPendingAnchor
	report.ChainTxHash = ""
	report.ChainBlockNumber = 0
	report.ChainAnchorTime = nil
	report.ChainAnchorAttempts = 0
	report.ChainAnchorNextAttemptAt = nil
	report.ChainAnchorLastError = ""
	return report, nil
}

func (s *Service) SyncFreshnessReport(ctx context.Context, report domain.ProductFreshnessReport) (domain.ProductFreshnessReport, error) {
	if s.chain == nil {
		return report, nil
	}
	if strings.TrimSpace(report.DataHash) == "" {
		var err error
		report, err = s.PrepareFreshnessReport(report)
		if err != nil {
			return domain.ProductFreshnessReport{}, err
		}
	}
	if report.ChainAnchorStatus == ChainAnchorStatusAnchored {
		return report, nil
	}
	if report.ChainAnchorNextAttemptAt != nil && s.now().UTC().Before(*report.ChainAnchorNextAttemptAt) {
		return report, nil
	}
	if strings.TrimSpace(report.ChainTxHash) != "" {
		receipt, err := s.chain.Receipt(ctx, report.ChainTxHash)
		if err == nil && receipt.Mined {
			return s.applyAnchoredFreshnessReport(report, receipt), nil
		}
		if err == nil {
			return report, nil
		}
		if strings.Contains(strings.ToLower(err.Error()), "reverted") {
			report.ChainTxHash = ""
		}
		return s.markFreshnessReportRetry(report, err), err
	}
	if reconciled, ok := s.reconcileCommittedFreshnessReport(ctx, report); ok {
		return reconciled, nil
	}

	commit, err := s.chain.CommitHash(ctx, freshnessRecordID(report.ReportID), report.DataHash, report.CreatedAt, report.Version)
	if err != nil {
		if commit.TxHash != "" {
			report.ChainTxHash = commit.TxHash
		}
		return s.markFreshnessReportRetry(report, err), err
	}
	report.ChainTxHash = commit.TxHash
	if commit.Mined {
		return s.applyAnchoredFreshnessReport(report, commit), nil
	}
	return report, nil
}

func (s *Service) ProcessPendingFreshnessReports(ctx context.Context, limit int) error {
	if s.reports == nil || s.chain == nil {
		return nil
	}
	reports, err := s.reports.ListByChainAnchorStatus(ctx, ChainAnchorStatusPending, limit)
	if err != nil {
		return err
	}
	for _, report := range reports {
		updated, syncErr := s.SyncFreshnessReport(ctx, report)
		if syncErr != nil && updated.ReportID == "" {
			// Prepare refused the row outright, so there is nothing safe to
			// save: writing back a zero value would erase the report.
			continue
		}
		if current, getErr := s.reports.GetByID(ctx, report.ReportID); getErr == nil && current.ReportID != "" && current.Version != report.Version {
			continue
		}
		if saveErr := s.reports.Save(ctx, updated); saveErr != nil {
			return saveErr
		}
	}
	return nil
}

func (s *Service) applyAnchoredFreshnessReport(report domain.ProductFreshnessReport, commit CommitResult) domain.ProductFreshnessReport {
	report.ChainTxHash = commit.TxHash
	report.ChainBlockNumber = commit.BlockNumber
	report.ChainAnchorStatus = ChainAnchorStatusAnchored
	report.IntegrityStatus = IntegrityStatusAnchored
	report.ChainAnchorAttempts = 0
	report.ChainAnchorNextAttemptAt = nil
	report.ChainAnchorLastError = ""
	if commit.BlockTime != nil {
		report.ChainAnchorTime = commit.BlockTime
	} else {
		now := s.now().UTC()
		report.ChainAnchorTime = &now
	}
	return report
}

func (s *Service) markFreshnessReportRetry(report domain.ProductFreshnessReport, cause error) domain.ProductFreshnessReport {
	report.ChainAnchorAttempts++
	next := s.now().UTC().Add(anchorRetryDelay(report.ChainAnchorAttempts))
	report.ChainAnchorNextAttemptAt = &next
	report.ChainAnchorLastError = compactError(cause)
	return report
}

func (s *Service) reconcileCommittedFreshnessReport(ctx context.Context, report domain.ProductFreshnessReport) (domain.ProductFreshnessReport, bool) {
	latest, err := s.chain.GetLatest(ctx, freshnessRecordID(report.ReportID))
	if err != nil || !latest.IsPresent || latest.IsRevoked || latest.Version != report.Version || !sameHash(latest.DataHash, report.DataHash) {
		return report, false
	}
	report.ChainAnchorStatus = ChainAnchorStatusAnchored
	report.IntegrityStatus = IntegrityStatusAnchored
	report.ChainAnchorTime = latest.Timestamp
	report.ChainAnchorAttempts = 0
	report.ChainAnchorNextAttemptAt = nil
	report.ChainAnchorLastError = ""
	return report, true
}

func freshnessRecordID(reportID string) string {
	return "freshness:" + strings.TrimSpace(reportID)
}
