package integrity

import (
	"context"
	"log"
	"time"
)

type WorkerConfig struct {
	PendingInterval time.Duration
	VerifyInterval  time.Duration
	PendingBatch    int
	VerifyBatch     int
}

func (s *Service) StartBackground(ctx context.Context, cfg WorkerConfig) {
	if s == nil || s.chain == nil || (s.pledges == nil && s.shops == nil && s.engagements == nil && s.reports == nil) {
		return
	}

	pendingInterval := cfg.PendingInterval
	if pendingInterval <= 0 {
		pendingInterval = 10 * time.Second
	}
	verifyInterval := cfg.VerifyInterval
	if verifyInterval <= 0 {
		verifyInterval = 1 * time.Minute
	}
	pendingBatch := cfg.PendingBatch
	if pendingBatch <= 0 {
		pendingBatch = 25
	}
	verifyBatch := cfg.VerifyBatch
	if verifyBatch <= 0 {
		verifyBatch = 50
	}

	go func() {
		ticker := time.NewTicker(pendingInterval)
		defer ticker.Stop()
		for {
			if err := s.ProcessPendingPledges(ctx, pendingBatch); err != nil {
				log.Printf("integrity pending anchor worker failed: %v", err)
			}
			if err := s.ProcessPendingShops(ctx, pendingBatch); err != nil {
				log.Printf("integrity pending shop anchor worker failed: %v", err)
			}
			// Follows and hearts move far more often than shops do. Anchoring
			// on the tick rather than on the tap is what keeps a popular
			// product from costing one transaction per heart.
			if err := s.ProcessPendingEngagementCounts(ctx, pendingBatch); err != nil {
				log.Printf("integrity pending engagement anchor worker failed: %v", err)
			}
			// Only reports the review worker verified land in this queue; a
			// disputed one keeps its row and never gets an anchor.
			if err := s.ProcessPendingFreshnessReports(ctx, pendingBatch); err != nil {
				log.Printf("integrity pending freshness anchor worker failed: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(verifyInterval)
		defer ticker.Stop()
		for {
			if err := s.VerifyAnchoredPledges(ctx, verifyBatch); err != nil {
				log.Printf("integrity verify worker failed: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
