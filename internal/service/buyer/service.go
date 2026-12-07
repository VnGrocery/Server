package buyer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	"vngrocery/internal/service/audit"
	bundletokenservice "vngrocery/internal/service/bundletoken"
	visionservice "vngrocery/internal/service/vision"
)

var ErrInvalidCheck = errors.New("invalid buyer check request")

// ErrRateLimited is the shared sentinel, kept under this name because handlers
// and tests already match on it.
var ErrRateLimited = domain.ErrRateLimited

const (
	BuyerCheckStatusCompleted = "completed"
	BuyerCheckStatusFlagged   = "flagged"
	BuyerCheckStatusRejected  = "rejected"

	// BuyerCheckStatusPendingReview is a check the buyer made but the scorer
	// never saw: the photo and the lot are recorded, the verdict is not. It
	// carries no weight in any trust score until the scorer supplies one.
	BuyerCheckStatusPendingReview = "pending_review"
)

// VerdictPending pairs with BuyerCheckStatusPendingReview. It is deliberately
// not one of the scored verdicts, so anything switching on verdict falls
// through to its neutral branch rather than crediting an unscored photo.
const VerdictPending = "pending"

type CheckInput struct {
	PledgeID       string
	BundleID       string
	BundleToken    string
	LocationStatus string
	BuyerUserID    string
	ClientIP       string
	ImageHash      string
	ImageCID       string
	ImageURL       string
	Image          visionservice.ImageInput
	// On-device Mobile ONNX scoring fields. Server does not run AI scoring;
	// mobile runs assets/models/freshness.onnx locally and submits its result.
	HasClientScore   bool
	ClientScore      float64
	ClientCategory   string
	ClientConfidence float64
	ScoreSource      string
	// UploadImage, when provided, is invoked only after auth/quota/lot checks
	// succeed so rejected requests never store orphan blobs in IPFS.
	UploadImage func(ctx context.Context) (cid string, url string, err error)
}

type ModerateInput struct {
	CheckID         string
	ModeratorUserID string
	ExpectedVersion int
	Status          string
	ModerationNote  string
}

type ListInput struct {
	ActorUserID    string
	CheckID        string
	ShopID         string
	BundleID       string
	ProductID      string
	BuyerUserID    string
	Status         string
	Verdict        string
	LocationStatus string
	CreatedAfter   time.Time
	CreatedBefore  time.Time
	Page           int
	PageSize       int
}

type ListResult struct {
	Items    []domain.BuyerCheck
	Page     int
	PageSize int
	Total    int
}

// MineItem is one of the reader's own checks with enough context to read it
// back weeks later. A row that says only "trusted" and a hash is a receipt for
// a purchase nobody can identify.
type MineItem struct {
	Check       domain.BuyerCheck
	ProductName string
	ShopName    string
}

type CheckResult struct {
	CheckID          string
	ShopID           string
	ProductID        string
	BundleID         string
	PolicyVersion    string
	HasPledge        bool
	PledgeID         string
	BuyerUserID      string

	// Empty means completed. Only the pending path sets it, so the scored
	// paths do not have to repeat the status they have always had.
	Status           string
	Trusted          bool
	Verdict          string
	PledgedScore     float64
	ActualScore      float64
	ScoreDelta       float64
	ScoreDeltaAbs    float64
	PledgedCategory  string
	ActualCategory   string
	ActualConfidence float64
	LocationStatus   string
	CategoryMatch    bool
	ImageHash        string
	ImageCID         string
	ImageURL         string
	Reasons          []string
}

type CheckService interface {
	Check(ctx context.Context, input CheckInput) (CheckResult, error)
}

type Service struct {
	pledges repository.PledgeRepository
	checks  repository.BuyerCheckRepository
	users   repository.UserRepository

	// Set through SetCatalogue; nil leaves the names blank rather than
	// failing the list.
	products repository.ProductRepository
	shops    repository.ShopRepository
	scorer   visionservice.ImageScorer
	audit    AuditLogger
	tokens   BundleTokenVerifier
	stats    Observer

	// Set through SetSettings; nil falls back to the default limits.
	settings SettingsReader
	now      func() time.Time
}

// SettingsReader is the slice of the settings service the quota check needs.
type SettingsReader interface {
	Get(ctx context.Context) (domain.RuntimeSettings, error)
}

func (s *Service) SetSettings(reader SettingsReader) { s.settings = reader }

type AuditLogger interface {
	Log(ctx context.Context, input audit.Input) error
}

type BundleTokenVerifier interface {
	VerifyAndConsume(ctx context.Context, input bundletokenservice.VerifyInput) (bundletokenservice.Claims, error)
}

type Observer interface {
	IncBuyerCheckRetried()
}

func NewService(pledges repository.PledgeRepository, checks repository.BuyerCheckRepository, users repository.UserRepository, scorer visionservice.ImageScorer, auditLogger AuditLogger) *Service {
	return &Service{
		pledges: pledges,
		checks:  checks,
		users:   users,
		scorer:  scorer,
		audit:   auditLogger,
		now:     time.Now,
	}
}

func (s *Service) SetBundleTokenVerifier(verifier BundleTokenVerifier) {
	s.tokens = verifier
}

func (s *Service) SetObserver(observer Observer) {
	s.stats = observer
}

func (s *Service) Check(ctx context.Context, input CheckInput) (CheckResult, error) {
	buyerUserID := strings.TrimSpace(input.BuyerUserID)
	if buyerUserID == "" {
		return CheckResult{}, fmt.Errorf("%w: buyerUserId is required", ErrInvalidCheck)
	}
	bundleID := strings.TrimSpace(input.BundleID)
	if bundleID == "" {
		return CheckResult{}, fmt.Errorf("%w: bundleId is required", ErrInvalidCheck)
	}
	bundleToken := strings.TrimSpace(input.BundleToken)
	locationStatus, err := normalizeLocationStatus(input.LocationStatus)
	if err != nil {
		return CheckResult{}, err
	}
	if s.checks == nil {
		return CheckResult{}, fmt.Errorf("buyer check repository is not configured")
	}
	if err := s.ensureQuota(ctx, buyerUserID); err != nil {
		return CheckResult{}, err
	}

	pledgeID := strings.TrimSpace(input.PledgeID)
	var tokenClaims bundletokenservice.Claims
	var pledge domain.Pledge

	if bundleToken != "" {
		if s.tokens == nil {
			return CheckResult{}, fmt.Errorf("%w: bundle token verifier is not configured", ErrInvalidCheck)
		}
		tokenClaims, err = s.tokens.VerifyAndConsume(ctx, bundletokenservice.VerifyInput{
			Token:            bundleToken,
			BuyerUserID:      buyerUserID,
			ClientIP:         strings.TrimSpace(input.ClientIP),
			ExpectedBundleID: bundleID,
			ExpectedPledgeID: pledgeID,
		})
		if err != nil {
			switch {
			case errors.Is(err, bundletokenservice.ErrExpiredToken):
				return CheckResult{}, fmt.Errorf("%w: bundleToken expired", ErrInvalidCheck)
			case errors.Is(err, bundletokenservice.ErrSuspiciousReplay):
				return CheckResult{}, fmt.Errorf("%w: suspicious bundleToken replay detected", ErrInvalidCheck)
			case errors.Is(err, bundletokenservice.ErrReplayToken):
				if existing, ok := s.lookupReplayRetry(ctx, buyerUserID, bundleID, pledgeID, strings.TrimSpace(input.ImageHash)); ok {
					if s.stats != nil {
						s.stats.IncBuyerCheckRetried()
					}
					return existing, nil
				}
				return CheckResult{}, fmt.Errorf("%w: bundleToken already used", ErrInvalidCheck)
			default:
				return CheckResult{}, fmt.Errorf("%w: invalid bundleToken", ErrInvalidCheck)
			}
		}
		if pledgeID == "" && strings.TrimSpace(tokenClaims.PledgeID) != "" {
			pledgeID = strings.TrimSpace(tokenClaims.PledgeID)
		}
		if s.pledges == nil {
			if pledgeID != "" {
				return CheckResult{}, fmt.Errorf("pledge repository is not configured")
			}
		} else if pledgeID != "" {
			pledge, err = s.pledges.GetByID(ctx, pledgeID)
			if err != nil {
				return CheckResult{}, err
			}
			if strings.TrimSpace(pledge.BundleID) != bundleID {
				return CheckResult{}, fmt.Errorf("%w: bundleId does not match pledge", ErrInvalidCheck)
			}
		}
	} else {
		// Static crate label flow (LO-...): lets shoppers at a real market stall
		// verify goods by scanning the printed lot label without requiring a
		// 30-minute single-use token per customer. Abuse is controlled via the
		// daily quota plus one check per user per lot per UTC day.
		if s.pledges == nil {
			return CheckResult{}, fmt.Errorf("%w: bundleToken is required", ErrInvalidCheck)
		}
		if pledgeID != "" {
			pledge, err = s.pledges.GetByID(ctx, pledgeID)
		} else {
			pledge, err = s.pledges.GetByBundleID(ctx, bundleID)
		}
		if err != nil || strings.TrimSpace(pledge.PledgeID) == "" {
			return CheckResult{}, fmt.Errorf("%w: bundleId was not found", ErrInvalidCheck)
		}
		if !strings.EqualFold(strings.TrimSpace(pledge.BundleID), bundleID) {
			return CheckResult{}, fmt.Errorf("%w: bundleId does not match pledge", ErrInvalidCheck)
		}
		pledgeID = pledge.PledgeID
		if existing, duplicate, dupErr := s.checkDailyLotDuplicate(ctx, buyerUserID, pledge.BundleID, strings.TrimSpace(input.ImageHash)); dupErr == nil {
			if existing.CheckID != "" {
				if s.stats != nil {
					s.stats.IncBuyerCheckRetried()
				}
				return existing, nil
			}
			if duplicate {
				return CheckResult{}, fmt.Errorf("%w: bạn đã kiểm tra lô hàng này hôm nay rồi", ErrRateLimited)
			}
		}
	}

	var scored visionservice.ScoreResult
	pending := false
	if input.HasClientScore {
		if input.ClientScore < 0 || input.ClientScore > 10 {
			return CheckResult{}, fmt.Errorf("%w: actualScore must be between 0 and 10", ErrInvalidCheck)
		}
		if input.ClientConfidence < 0 || input.ClientConfidence > 1 {
			return CheckResult{}, fmt.Errorf("%w: actualConfidence must be between 0 and 1", ErrInvalidCheck)
		}
		clientCat := strings.ToLower(strings.TrimSpace(input.ClientCategory))
		if clientCat == "not_food" || strings.Contains(clientCat, "non_food") {
			return CheckResult{}, fmt.Errorf("%w: ảnh không phải thực phẩm/nông sản", ErrInvalidCheck)
		}
		if clientCat == "" {
			clientCat = strings.TrimSpace(pledge.Category)
			if clientCat == "" {
				clientCat = "fresh_produce"
			}
		}
		scored = visionservice.ScoreResult{
			Score:      input.ClientScore,
			Category:   clientCat,
			Confidence: input.ClientConfidence,
		}
	} else if s.scorer != nil {
		scored, err = s.scorer.Score(ctx, input.Image)
		switch {
		case errors.Is(err, visionservice.ErrProviderUnavailable):
			pending = true
		case err != nil:
			return CheckResult{}, err
		}
	} else {
		pending = true
	}

	var result CheckResult
	switch {
	case pending:
		result = pendingResult(pledge, pledgeID, bundleID, locationStatus)
	case pledgeID == "":
		result = standaloneQualityResult(scored, bundleID, locationStatus)
	default:
		result = comparePledge(pledge, scored, locationStatus)
	}
	if result.ShopID == "" {
		result.ShopID = tokenClaims.ShopID
	}
	if result.ProductID == "" {
		result.ProductID = tokenClaims.ProductID
	}
	result.BuyerUserID = buyerUserID
	result.ImageHash = strings.TrimSpace(input.ImageHash)
	result.ImageCID = strings.TrimSpace(input.ImageCID)
	result.ImageURL = strings.TrimSpace(input.ImageURL)
	if result.ImageCID == "" && input.UploadImage != nil {
		if cid, imgURL, uploadErr := input.UploadImage(ctx); uploadErr == nil {
			result.ImageCID = strings.TrimSpace(cid)
			result.ImageURL = strings.TrimSpace(imgURL)
		}
	}
	return s.persistCheck(ctx, result)
}

// pendingResult is what a check looks like before anything has scored it: the
// pledge it was made against, and nothing claimed about the photo.
//
// ActualScore stays zero rather than borrowing the pledged one. A buyer check
// exists to disagree with the seller, so seeding it with the seller's own
// number would make every unscored check read as agreement.
func pendingResult(pledge domain.Pledge, pledgeID, bundleID, locationStatus string) CheckResult {
	return CheckResult{
		ShopID:          pledge.ShopID,
		ProductID:       pledge.ProductID,
		BundleID:        bundleID,
		PolicyVersion:   policyVersionV1,
		HasPledge:       strings.TrimSpace(pledgeID) != "",
		PledgeID:        strings.TrimSpace(pledgeID),
		Status:          BuyerCheckStatusPendingReview,
		Trusted:         false,
		Verdict:         VerdictPending,
		PledgedScore:    pledge.Score,
		PledgedCategory: pledge.Category,
		LocationStatus:  locationStatus,
		CategoryMatch:   false,
		Reasons:         []string{"awaiting_ai_review"},
	}
}

func (s *Service) Moderate(ctx context.Context, input ModerateInput) (domain.BuyerCheck, error) {
	if strings.TrimSpace(input.CheckID) == "" {
		return domain.BuyerCheck{}, fmt.Errorf("%w: checkId is required", ErrInvalidCheck)
	}
	if strings.TrimSpace(input.ModeratorUserID) == "" {
		return domain.BuyerCheck{}, fmt.Errorf("%w: moderatorUserId is required", ErrInvalidCheck)
	}
	if input.ExpectedVersion <= 0 {
		return domain.BuyerCheck{}, fmt.Errorf("%w: expectedVersion must be positive", ErrInvalidCheck)
	}
	if s.checks == nil || s.users == nil {
		return domain.BuyerCheck{}, fmt.Errorf("buyer check moderation dependencies are not configured")
	}
	if err := s.ensureAdmin(ctx, input.ModeratorUserID); err != nil {
		return domain.BuyerCheck{}, err
	}

	check, err := s.checks.GetByID(ctx, strings.TrimSpace(input.CheckID))
	if err != nil || check.CheckID == "" {
		return domain.BuyerCheck{}, err
	}
	if check.Version != input.ExpectedVersion {
		return domain.BuyerCheck{}, fmt.Errorf("%w: version conflict", ErrInvalidCheck)
	}
	status, err := validateModerationStatus(input.Status)
	if err != nil {
		return domain.BuyerCheck{}, err
	}

	before := check
	check.Status = status
	check.Version++
	check.ModeratedByUserID = strings.TrimSpace(input.ModeratorUserID)
	check.ModerationNote = strings.TrimSpace(input.ModerationNote)
	check.Reasons = removeReason(check.Reasons, "awaiting_ai_review")
	if strings.EqualFold(strings.TrimSpace(check.Verdict), VerdictPending) || strings.TrimSpace(check.Verdict) == "" {
		switch status {
		case BuyerCheckStatusCompleted:
			check.Verdict = "trusted"
			check.Trusted = true
			check.CategoryMatch = true
		case BuyerCheckStatusFlagged:
			check.Verdict = "warning"
			check.Trusted = false
		case BuyerCheckStatusRejected:
			check.Verdict = "rejected"
			check.Trusted = false
		}
	} else if strings.EqualFold(strings.TrimSpace(check.Verdict), BuyerCheckStatusRejected) && status == BuyerCheckStatusCompleted {
		check.Verdict = "trusted"
		check.Trusted = true
	}
	now := s.now().UTC()
	check.ModeratedAt = &now
	check.UpdatedAt = now
	if err := s.checks.Save(ctx, check); err != nil {
		return domain.BuyerCheck{}, err
	}
	if s.audit != nil {
		if err := s.audit.Log(ctx, audit.Input{
			ActorUserID:     input.ModeratorUserID,
			ResourceType:    "buyer_check",
			ResourceID:      check.CheckID,
			ResourceVersion: check.Version,
			Action:          "buyer_check.moderated",
			Status:          check.Status,
			Payload: audit.MutationPayload{
				Before: before,
				After:  check,
			},
		}); err != nil {
			return domain.BuyerCheck{}, err
		}
	}

	return check, nil
}

func (s *Service) List(ctx context.Context, input ListInput) (ListResult, error) {
	if strings.TrimSpace(input.ActorUserID) == "" {
		return ListResult{}, fmt.Errorf("%w: actorUserId is required", ErrInvalidCheck)
	}
	if s.checks == nil || s.users == nil {
		return ListResult{}, fmt.Errorf("buyer check list dependencies are not configured")
	}
	if err := s.ensureAdmin(ctx, input.ActorUserID); err != nil {
		return ListResult{}, err
	}

	page := input.Page
	if page <= 0 {
		page = 1
	}
	pageSize := input.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}

	items, err := s.checks.List(ctx, repository.BuyerCheckListFilter{
		CheckID:        strings.TrimSpace(input.CheckID),
		ShopID:         strings.TrimSpace(input.ShopID),
		BundleID:       strings.TrimSpace(input.BundleID),
		ProductID:      strings.TrimSpace(input.ProductID),
		BuyerUserID:    strings.TrimSpace(input.BuyerUserID),
		Status:         strings.TrimSpace(input.Status),
		Verdict:        strings.TrimSpace(input.Verdict),
		LocationStatus: strings.TrimSpace(input.LocationStatus),
		CreatedAfter:   input.CreatedAfter,
		CreatedBefore:  input.CreatedBefore,
	})
	if err != nil {
		return ListResult{}, err
	}

	total := len(items)
	start := (page - 1) * pageSize
	if start >= total {
		return ListResult{Items: []domain.BuyerCheck{}, Page: page, PageSize: pageSize, Total: total}, nil
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	return ListResult{
		Items:    items[start:end],
		Page:     page,
		PageSize: pageSize,
		Total:    total,
	}, nil
}

const (
	policyVersionV1       = "trust_policy_v1"
	trustedMaxScoreDelta  = 1.0
	warningMaxScoreDelta  = 2.5
	minRequiredConfidence = 0.60
	replayRetryWindow     = 10 * time.Minute
)

func standaloneQualityResult(scored visionservice.ScoreResult, bundleID string, locationStatus string) CheckResult {
	return CheckResult{
		PolicyVersion:    policyVersionV1,
		HasPledge:        false,
		Trusted:          false,
		Verdict:          "no_pledge",
		BundleID:         bundleID,
		ActualScore:      scored.Score,
		ActualCategory:   scored.Category,
		ActualConfidence: scored.Confidence,
		LocationStatus:   locationStatus,
		CategoryMatch:    false,
		Reasons:          []string{"no_seller_pledge"},
	}
}

func comparePledge(pledge domain.Pledge, scored visionservice.ScoreResult, locationStatus string) CheckResult {
	scoreDelta := scored.Score - pledge.Score
	absoluteDelta := math.Abs(scoreDelta)
	categoryMatch := categoriesCompatible(pledge.Category, scored.Category)
	confidenceEnough := scored.Confidence >= minRequiredConfidence

	reasons := make([]string, 0, 2)
	verdict := "warning"
	trusted := false

	if !categoryMatch {
		reasons = append(reasons, "category_mismatch")
	}
	if !confidenceEnough {
		reasons = append(reasons, "low_ai_confidence")
	}

	switch {
	case categoryMatch && confidenceEnough && absoluteDelta <= trustedMaxScoreDelta:
		trusted = true
		verdict = "trusted"
	case !categoryMatch || absoluteDelta > warningMaxScoreDelta:
		verdict = "high_risk"
		if absoluteDelta > warningMaxScoreDelta {
			reasons = append(reasons, "score_gap_high")
		}
	default:
		reasons = append(reasons, "score_gap_warning")
	}

	return CheckResult{
		ShopID:           pledge.ShopID,
		ProductID:        pledge.ProductID,
		BundleID:         pledge.BundleID,
		PolicyVersion:    policyVersionV1,
		HasPledge:        true,
		PledgeID:         pledge.PledgeID,
		Trusted:          trusted,
		Verdict:          verdict,
		PledgedScore:     pledge.Score,
		ActualScore:      scored.Score,
		ScoreDelta:       scoreDelta,
		ScoreDeltaAbs:    absoluteDelta,
		PledgedCategory:  pledge.Category,
		ActualCategory:   scored.Category,
		ActualConfidence: scored.Confidence,
		LocationStatus:   locationStatus,
		CategoryMatch:    categoryMatch,
		Reasons:          reasons,
	}
}

func (s *Service) persistCheck(ctx context.Context, result CheckResult) (CheckResult, error) {
	check := result.toBuyerCheck(uuid.NewString(), s.now().UTC())
	if err := s.checks.Save(ctx, check); err != nil {
		return CheckResult{}, err
	}
	result.CheckID = check.CheckID

	if s.audit != nil {
		if err := s.audit.Log(ctx, audit.Input{
			ActorUserID:     result.BuyerUserID,
			ResourceType:    "buyer_check",
			ResourceID:      result.CheckID,
			ResourceVersion: 1,
			Action:          "buyer_check." + check.Status,
			Status:          check.Status,
			Payload:         audit.MutationPayload{After: check},
		}); err != nil {
			// The check is already in the database at this point. Returning the
			// error here reported a success as a failure: the buyer saw it fail,
			// retried, and spent a second bundle token on a row that existed.
			// The missing audit entry is real and is logged as such, but it is
			// the operator's problem, not something to charge the buyer for.
			log.Printf("buyer check %s saved without an audit entry: %v", check.CheckID, err)
		}
	}

	return result, nil
}

func (r CheckResult) toBuyerCheck(checkID string, createdAt time.Time) domain.BuyerCheck {
	return domain.BuyerCheck{
		CheckID:          checkID,
		ShopID:           r.ShopID,
		ProductID:        r.ProductID,
		BundleID:         r.BundleID,
		PledgeID:         r.PledgeID,
		BuyerUserID:      r.BuyerUserID,
		Status:           r.status(),
		Version:          1,
		PolicyVersion:    r.PolicyVersion,
		Trusted:          r.Trusted,
		Verdict:          r.Verdict,
		PledgedScore:     r.PledgedScore,
		ActualScore:      r.ActualScore,
		ScoreDelta:       r.ScoreDelta,
		ScoreDeltaAbs:    r.ScoreDeltaAbs,
		PledgedCategory:  r.PledgedCategory,
		ActualCategory:   r.ActualCategory,
		ActualConfidence: r.ActualConfidence,
		LocationStatus:   r.LocationStatus,
		CategoryMatch:    r.CategoryMatch,
		ImageHash:        r.ImageHash,
		ImageCID:         r.ImageCID,
		ImageURL:         r.ImageURL,
		Reasons:          r.Reasons,
		CreatedAt:        createdAt,
		UpdatedAt:        createdAt,
	}
}

func (r CheckResult) status() string {
	if strings.TrimSpace(r.Status) == "" {
		return BuyerCheckStatusCompleted
	}
	return r.Status
}

func normalizeLocationStatus(raw string) (string, error) {
	status := strings.TrimSpace(strings.ToLower(raw))
	if status == "" {
		return "reference_only", nil
	}
	switch status {
	case "verified_near_shop", "reference_only", "too_far_from_shop", "shop_location_missing":
		return status, nil
	default:
		return "", fmt.Errorf("%w: invalid locationStatus", ErrInvalidCheck)
	}
}

// SetCatalogue gives the service the names behind the ids. It is a setter
// rather than a constructor argument so that every existing caller and test
// keeps working; without it ListMine still returns the checks, just unnamed.
func (s *Service) SetCatalogue(products repository.ProductRepository, shops repository.ShopRepository) {
	s.products = products
	s.shops = shops
}

// ListMine returns the reader's own checks, newest first.
//
// This is the only list a buyer can ask for, and it is the whole gate on the
// account entry that shows it: a reader who has never photographed anything at
// a stall has nothing here, and the screen says so rather than inventing rows.
func (s *Service) ListMine(ctx context.Context, buyerUserID string) ([]MineItem, error) {
	buyerUserID = strings.TrimSpace(buyerUserID)
	if buyerUserID == "" {
		return nil, fmt.Errorf("%w: buyerUserId is required", ErrInvalidCheck)
	}
	if s.checks == nil {
		return nil, fmt.Errorf("buyer check list dependencies are not configured")
	}
	checks, err := s.checks.ListByBuyerUserID(ctx, buyerUserID)
	if err != nil {
		return nil, err
	}

	productNames := make(map[string]string)
	shopNames := make(map[string]string)
	items := make([]MineItem, 0, len(checks))
	for _, check := range checks {
		items = append(items, MineItem{
			Check:       check,
			ProductName: s.lookupProductName(ctx, check.ProductID, productNames),
			ShopName:    s.lookupShopName(ctx, check.ShopID, shopNames),
		})
	}
	return items, nil
}

func (s *Service) lookupProductName(ctx context.Context, productID string, cache map[string]string) string {
	productID = strings.TrimSpace(productID)
	if s.products == nil || productID == "" {
		return ""
	}
	if name, ok := cache[productID]; ok {
		return name
	}
	name := ""
	if product, err := s.products.GetByID(ctx, productID); err == nil {
		name = product.Name
	}
	cache[productID] = name
	return name
}

func (s *Service) lookupShopName(ctx context.Context, shopID string, cache map[string]string) string {
	shopID = strings.TrimSpace(shopID)
	if s.shops == nil || shopID == "" {
		return ""
	}
	if name, ok := cache[shopID]; ok {
		return name
	}
	name := ""
	if shop, err := s.shops.GetByID(ctx, shopID); err == nil {
		name = shop.Name
	}
	cache[shopID] = name
	return name
}

func (s *Service) ensureQuota(ctx context.Context, buyerUserID string) error {
	limits := s.runtimeSettings(ctx)
	window := limits.RateLimitWindow()
	now := s.now().UTC()

	// Filtered in the query rather than listing a buyer's whole history and
	// counting in memory: the cost of one check should not grow with every
	// check they have ever made.
	checks, err := s.checks.List(ctx, repository.BuyerCheckListFilter{
		BuyerUserID:  buyerUserID,
		CreatedAfter: now.Add(-window),
	})
	if err != nil {
		return err
	}
	if len(checks) >= limits.BuyerCheckPerHour {
		// List sorts newest first, so the last entry is the one that falls out
		// of the window first.
		oldest := checks[len(checks)-1].CreatedAt
		return domain.RateLimitedError{RetryAfter: retryAfter(oldest, window, now)}
	}
	return nil
}

// retryAfter is how long until the oldest entry drops out of the window.
func retryAfter(oldest time.Time, window time.Duration, now time.Time) time.Duration {
	wait := oldest.Add(window).Sub(now)
	if wait < 0 {
		return 0
	}
	return wait
}

// runtimeSettings falls back to the defaults when no reader is wired or the
// read fails, so a settings outage cannot silently remove the limit.
func (s *Service) runtimeSettings(ctx context.Context) domain.RuntimeSettings {
	if s.settings == nil {
		return domain.DefaultRuntimeSettings()
	}
	loaded, err := s.settings.Get(ctx)
	if err != nil {
		return domain.DefaultRuntimeSettings()
	}
	return loaded.Normalized()
}

func (s *Service) ensureAdmin(ctx context.Context, userID string) error {
	user, err := s.users.GetByID(ctx, strings.TrimSpace(userID))
	if err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(user.Role), "admin") {
		return fmt.Errorf("forbidden")
	}
	return nil
}

func (s *Service) lookupReplayRetry(ctx context.Context, buyerUserID, bundleID, pledgeID, imageHash string) (CheckResult, bool) {
	if imageHash == "" {
		return CheckResult{}, false
	}
	checks, err := s.checks.ListByBuyerUserID(ctx, buyerUserID)
	if err != nil {
		return CheckResult{}, false
	}
	since := s.now().UTC().Add(-replayRetryWindow)
	for _, check := range checks {
		if check.CreatedAt.Before(since) {
			break
		}
		if check.BundleID != bundleID || check.ImageHash != imageHash {
			continue
		}
		if strings.TrimSpace(pledgeID) != "" && check.PledgeID != strings.TrimSpace(pledgeID) {
			continue
		}
		return checkToResult(check), true
	}
	return CheckResult{}, false
}

// checkDailyLotDuplicate enforces at most one static-lot check per user per
// bundle per UTC day, while returning the existing result idempotently if the
// exact same photo is retried.
func (s *Service) checkDailyLotDuplicate(ctx context.Context, buyerUserID, bundleID, imageHash string) (CheckResult, bool, error) {
	checks, err := s.checks.ListByBuyerUserID(ctx, buyerUserID)
	if err != nil {
		return CheckResult{}, false, err
	}
	y, m, d := s.now().UTC().Date()
	startOfDay := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	for _, check := range checks {
		if check.CreatedAt.UTC().Before(startOfDay) {
			break
		}
		if !strings.EqualFold(strings.TrimSpace(check.BundleID), strings.TrimSpace(bundleID)) {
			continue
		}
		if imageHash != "" && check.ImageHash == imageHash {
			return checkToResult(check), true, nil
		}
		return CheckResult{}, true, nil
	}
	return CheckResult{}, false, nil
}

// categoriesCompatible compares a seller pledge's broad grocery category with
// an AI scorer's label. Offline heuristic labels (estimated_*) and generic
// produce labels do not falsely flag valid produce as high_risk, while
// genuinely mismatched food families (e.g., meat vs vegetables, or not_food)
// still return false.
func categoriesCompatible(pledged, actual string) bool {
	p := strings.ToLower(strings.TrimSpace(pledged))
	a := strings.ToLower(strings.TrimSpace(actual))
	if p == "" || a == "" {
		return false
	}
	if p == a {
		return true
	}
	if a == "not_food" || strings.Contains(a, "non_food") {
		return false
	}
	// On-device ONNX freshness model outputs produce freshness states
	// ("fresh", "spoiled", "wilted", "fresh_produce") rather than sub-taxonomy;
	// accept those as compatible with any pledged produce category, while still
	// rejecting explicitly incompatible labels (e.g., meat vs vegetables, or poor_storage).
	switch a {
	case "fresh", "spoiled", "wilted", "fresh_produce", "mixed_produce":
		return true
	}
	return canonicalFoodFamily(p) != "" && canonicalFoodFamily(p) == canonicalFoodFamily(a)
}

func canonicalFoodFamily(label string) string {
	switch {
	case strings.Contains(label, "veg"), strings.Contains(label, "leaf"), strings.Contains(label, "green"),
		strings.Contains(label, "rau"), strings.Contains(label, "cu_cai"), strings.Contains(label, "cu_qua"),
		strings.Contains(label, "rau_cu"), strings.Contains(label, "tuber"), strings.Contains(label, "herb"):
		return "vegetables"
	case strings.Contains(label, "fruit"), strings.Contains(label, "qua"), strings.Contains(label, "berry"),
		strings.Contains(label, "citrus"), strings.Contains(label, "apple"), strings.Contains(label, "mango"):
		return "fruit"
	case strings.Contains(label, "meat"), strings.Contains(label, "pork"), strings.Contains(label, "beef"),
		strings.Contains(label, "chicken"), strings.Contains(label, "poultry"), strings.Contains(label, "thit"),
		strings.Contains(label, "gia_cam"), strings.Contains(label, "gia_suc"):
		return "meat"
	case strings.Contains(label, "sea"), strings.Contains(label, "fish"), strings.Contains(label, "shrimp"),
		strings.Contains(label, "squid"), strings.Contains(label, "crab"), strings.Contains(label, "hai_san"):
		return "seafood"
	case strings.Contains(label, "dairy"), strings.Contains(label, "milk"), strings.Contains(label, "egg"):
		return "dairy"
	case strings.Contains(label, "dry"), strings.Contains(label, "rice"), strings.Contains(label, "grain"):
		return "dry_goods"
	default:
		return label
	}
}

func checkToResult(check domain.BuyerCheck) CheckResult {
	return CheckResult{
		CheckID:          check.CheckID,
		ShopID:           check.ShopID,
		ProductID:        check.ProductID,
		BundleID:         check.BundleID,
		PolicyVersion:    check.PolicyVersion,
		HasPledge:        strings.TrimSpace(check.PledgeID) != "",
		PledgeID:         check.PledgeID,
		BuyerUserID:      check.BuyerUserID,
		Status:           check.Status,
		Trusted:          check.Trusted,
		Verdict:          check.Verdict,
		PledgedScore:     check.PledgedScore,
		ActualScore:      check.ActualScore,
		ScoreDelta:       check.ScoreDelta,
		ScoreDeltaAbs:    check.ScoreDeltaAbs,
		PledgedCategory:  check.PledgedCategory,
		ActualCategory:   check.ActualCategory,
		ActualConfidence: check.ActualConfidence,
		LocationStatus:   check.LocationStatus,
		CategoryMatch:    check.CategoryMatch,
		ImageHash:        check.ImageHash,
		ImageCID:         check.ImageCID,
		ImageURL:         check.ImageURL,
		Reasons:          check.Reasons,
	}
}

func validateModerationStatus(status string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(status))
	switch normalized {
	case BuyerCheckStatusCompleted, BuyerCheckStatusFlagged, BuyerCheckStatusRejected:
		return normalized, nil
	default:
		return "", fmt.Errorf("%w: invalid status", ErrInvalidCheck)
	}
}

func removeReason(reasons []string, target string) []string {
	if len(reasons) == 0 {
		return reasons
	}
	filtered := make([]string, 0, len(reasons))
	for _, r := range reasons {
		if strings.EqualFold(strings.TrimSpace(r), target) {
			continue
		}
		filtered = append(filtered, r)
	}
	return filtered
}
