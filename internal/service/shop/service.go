package shop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	"vngrocery/internal/service/audit"
	notificationsvc "vngrocery/internal/service/notification"
	"vngrocery/internal/textsearch"
)

var (
	ErrInvalidShop        = errors.New("invalid shop request")
	ErrForbidden          = errors.New("forbidden")
	ErrNotFound           = errors.New("shop not found")
	ErrAdminRequired      = errors.New("admin role is required")
	ErrVersionConflict    = errors.New("version conflict")
	ErrShopAlreadyExists  = errors.New("account already owns a shop")
	ErrSellerRoleRequired = errors.New("account is not approved to open a shop")
)

const (
	ShopStatusActive        = "active"
	ShopStatusPendingReview = "pending_review"
	ShopStatusSuspended     = "suspended"
	ShopStatusRejected      = "rejected"
	ShopStatusDeleted       = "deleted"
	ReviewStatusActive      = "active"
	defaultPage             = 1
	defaultPageSize         = 20
	maxPageSize             = 100
	trustedDeltaThreshold   = 1.0
	warningDeltaThreshold   = 2.5
)

// How long an account has to wait before rewriting its review of a shop.
//
// One account holds one review per shop, and rewriting it moves the shop's
// rating. Without a wait an account could drag that rating up and down as
// fast as it could press the button, which is a review system only in name.
const reviewCooldown = 6 * time.Hour

type CreateInput struct {
	OwnerUserID string

	// The role on the caller's token. Opening a shop is not self-service: an
	// admin grants the seller role first, so this is checked here rather than
	// left to the client, which used to decide it by flipping a local switch.
	OwnerRole string

	Name        string
	Description string
	Address     string
	Phone       string
	Zalo        string
	OpenHours   string
	Latitude    float64
	Longitude   float64
}

type UpdateInput struct {
	ShopID          string
	OwnerUserID     string
	ExpectedVersion int

	// Why the owner is making this change. Required: it is signed with the
	// rest of the event.
	ChangeReason string

	Name        string
	Description string
	Address     string
	Phone       string
	Zalo        string
	OpenHours   string
	Latitude    float64
	Longitude   float64

	CommentModeration bool
}

type ModerateInput struct {
	ShopID          string
	ModeratorUserID string
	ExpectedVersion int
	Status          string
	ModerationNote  string
}

type DeleteInput struct {
	ChangeReason string

	ShopID          string
	OwnerUserID     string
	ExpectedVersion int
}

type PledgeHistoryInput struct {
	ShopID    string
	ProductID string
	Category  string
}

type PledgeIntegrityInput struct {
	ShopID   string
	PledgeID string
	DataHash string
}

type PledgeProofBundle struct {
	PledgeID           string
	ShopID             string
	ProductID          string
	BundleID           string
	Score              float64
	Category           string
	Confidence         float64
	CommittedAt        time.Time
	ImageHash          string
	ImageCID           string
	ProofStatus        string
	ProofHeadline      string
	ProofSummary       string
	RecommendedActions []string
	Integrity          PledgeIntegrityView
}

type ModeratePledgeIntegrityInput struct {
	ShopID          string
	PledgeID        string
	ActorUserID     string
	ExpectedVersion int
}

type ListInput struct {
	Page               int
	PageSize           int
	Query              string
	Status             string
	OwnerUserID        string
	ActorUserID        string
	IncludeAllStatuses bool

	// Near narrows the result to shops around a point and orders them nearest
	// first. Ignored unless it describes a usable circle.
	Near NearFilter
}

type TrustSummary struct {
	HasPledges         bool
	PledgeCount        int
	LatestPledgeID     string
	LatestPledgeStatus string
	LatestScore        float64
	LatestCategory     string
	LatestConfidence   float64
	LastCommittedAt    *time.Time
	Score              float64
	Grade              string
	FormulaVersion     string
	PledgeScore        float64
	ReviewScore        float64
	BuyerCheckScore    float64
	ConsistencyScore   float64
	RecencyScore       float64
	CoverageScore      float64
	BuyerCheckCount    int
	TrustedCheckCount  int
	HighRiskCheckCount int

	// Buyer photos recorded but not yet scored. Reported so a shop can see
	// that evidence exists and is simply not counted yet, rather than the
	// checks appearing to have vanished.
	PendingCheckCount int

	// Comments are the only part of the score the shop itself can suppress, so
	// what was held back is reported next to what was published.
	CommentScore         float64
	CommentModeration    bool
	CommentCount         int
	CommentPendingCount  int
	CommentRejectedCount int

	Reasons []string
}

type RatingSummary struct {
	RatingCount   int
	AverageRating float64
}

type ShopView struct {
	Shop          domain.Shop
	TrustSummary  TrustSummary
	RatingSummary RatingSummary

	// DistanceKm from the point in ListInput.Near. Nil when the listing was not
	// filtered by location, so a client can tell "0.0 km away" from "unknown".
	DistanceKm *float64
}

type ListResult struct {
	Items    []ShopView
	Page     int
	PageSize int
	Total    int
	HasNext  bool
}

type Service struct {
	shops         repository.ShopRepository
	pledges       repository.PledgeRepository
	checks        repository.BuyerCheckRepository
	reviews       repository.ShopReviewRepository
	comments      repository.ProductCommentRepository
	users         repository.UserRepository
	audit         AuditLogger
	integrity     PledgeIntegrityReader
	shopIntegrity ShopIntegrityManager
	notifier      notificationsvc.Notifier
	now           func() time.Time
}

type AuditLogger interface {
	Log(ctx context.Context, input audit.Input) error
}

type PledgeIntegrityReader interface {
	GetPledgeIntegrity(ctx context.Context, pledge domain.Pledge) (PledgeIntegrityView, error)
	VerifyPledgeHash(ctx context.Context, pledge domain.Pledge, dataHash string) (PledgeIntegrityView, error)
	ReanchorPledge(ctx context.Context, pledge domain.Pledge) (domain.Pledge, error)
	RevokePledge(ctx context.Context, pledge domain.Pledge) (domain.Pledge, error)
}

type ShopIntegrityManager interface {
	PrepareShop(shop domain.Shop) (domain.Shop, error)
}

type PledgeIntegrityView struct {
	PledgeID          string
	ShopID            string
	DataHash          string
	ProvidedDataHash  string
	ChainTxHash       string
	ChainBlockNumber  int64
	ChainAnchorStatus string
	ChainAnchorTime   *time.Time
	IntegrityStatus   string
	OnChainMatch      bool
	ProvidedHashMatch bool
	OnChainDataHash   string
	OnChainVersion    int
	OnChainTimestamp  *time.Time
	OnChainPresent    bool
	MismatchReason    string
	LastCheckedAt     *time.Time
	CanReanchor       bool
	CanRevoke         bool
}

func buildProofBundle(pledge domain.Pledge, integrity PledgeIntegrityView) PledgeProofBundle {
	committedAt := pledge.CommittedAt
	if committedAt.IsZero() {
		committedAt = pledge.CreatedAt
	}
	bundle := PledgeProofBundle{
		PledgeID:           pledge.PledgeID,
		ShopID:             pledge.ShopID,
		ProductID:          pledge.ProductID,
		BundleID:           pledge.BundleID,
		Score:              pledge.Score,
		Category:           pledge.Category,
		Confidence:         pledge.Confidence,
		CommittedAt:        committedAt,
		ImageHash:          pledge.ImageHash,
		ImageCID:           pledge.ImageCID,
		RecommendedActions: []string{},
		Integrity:          integrity,
	}

	switch {
	case integrity.IntegrityStatus == "mismatch_detected":
		bundle.ProofStatus = "warning"
		bundle.ProofHeadline = "Phát hiện sai lệch dữ liệu"
		bundle.ProofSummary = "Dữ liệu hiện tại không còn khớp với bản ghi đã được neo lên blockchain."
		bundle.RecommendedActions = []string{"show_warning", "contact_admin", "consider_reanchor"}
	case integrity.IntegrityStatus == "revoked":
		bundle.ProofStatus = "revoked"
		bundle.ProofHeadline = "Cam kết đã bị thu hồi"
		bundle.ProofSummary = "Bản ghi này đã bị thu hồi trên lớp xác thực và không còn được xem là cam kết hợp lệ."
		bundle.RecommendedActions = []string{"hide_trust_badge", "show_revoked_state"}
	case integrity.ChainAnchorStatus != "anchored":
		bundle.ProofStatus = "pending"
		bundle.ProofHeadline = "Đang chờ neo lên blockchain"
		bundle.ProofSummary = "Cam kết đã được tạo và đang chờ xác nhận bản ghi lên blockchain."
		bundle.RecommendedActions = []string{"show_pending_badge", "retry_later"}
	case integrity.OnChainMatch:
		bundle.ProofStatus = "verified"
		bundle.ProofHeadline = "Cam kết đã được xác thực"
		bundle.ProofSummary = "Mã băm dữ liệu trong cơ sở dữ liệu trùng khớp hoàn toàn với bản ghi trên blockchain."
		bundle.RecommendedActions = []string{"show_verified_badge"}
	default:
		bundle.ProofStatus = "unknown"
		bundle.ProofHeadline = "Chưa xác thực được"
		bundle.ProofSummary = "Hệ thống chưa có đủ thông tin để kết luận trạng thái minh bạch của cam kết này."
		bundle.RecommendedActions = []string{"show_neutral_state"}
	}

	if integrity.ProvidedDataHash != "" && !integrity.ProvidedHashMatch {
		bundle.ProofStatus = "warning"
		bundle.ProofHeadline = "Mã băm đối chiếu không khớp"
		bundle.ProofSummary = "Mã băm được cung cấp không trùng với bản ghi cam kết hiện tại."
		bundle.RecommendedActions = []string{"show_warning", "refresh_record"}
	}

	return bundle
}

func NewService(shops repository.ShopRepository, pledges repository.PledgeRepository, checks repository.BuyerCheckRepository, reviews repository.ShopReviewRepository, users repository.UserRepository, auditLogger AuditLogger) *Service {
	return &Service{
		shops:   shops,
		pledges: pledges,
		checks:  checks,
		reviews: reviews,
		users:   users,
		audit:   auditLogger,
		now:     time.Now,
	}
}

// SetProductCommentRepository gives the trust score access to product
// comments. It is a setter rather than a constructor argument because the
// comment service owns writing them; this side only reads, to score them.
func (s *Service) SetProductCommentRepository(comments repository.ProductCommentRepository) {
	s.comments = comments
}

func (s *Service) SetPledgeIntegrityReader(reader PledgeIntegrityReader) {
	s.integrity = reader
}

func (s *Service) SetShopIntegrityManager(manager ShopIntegrityManager) {
	s.shopIntegrity = manager
}

// SetNotifier is optional: nil means the server runs without notifications.
func (s *Service) SetNotifier(notifier notificationsvc.Notifier) {
	s.notifier = notifier
}

type ReviewInput struct {
	ShopID          string
	ReviewerUserID  string
	ExpectedVersion int
	Rating          int
	Comment         string
	ImageURLs       []string
}

type DeleteReviewInput struct {
	ShopID          string
	ReviewerUserID  string
	ExpectedVersion int
}

func (s *Service) Create(ctx context.Context, input CreateInput) (domain.Shop, error) {
	if err := validate(input.OwnerUserID, input.Name, input.Address, input.Latitude, input.Longitude); err != nil {
		return domain.Shop{}, err
	}
	ownerRole := input.OwnerRole
	if s.users != nil {
		if dbUser, userErr := s.users.GetByID(ctx, strings.TrimSpace(input.OwnerUserID)); userErr == nil && dbUser.UserID != "" {
			if !strings.EqualFold(strings.TrimSpace(dbUser.Status), "active") && strings.TrimSpace(dbUser.Status) != "" {
				return domain.Shop{}, ErrForbidden
			}
			if strings.TrimSpace(dbUser.Role) != "" {
				ownerRole = dbUser.Role
			}
		}
	}
	if !canOpenShop(ownerRole) {
		return domain.Shop{}, ErrSellerRoleRequired
	}
	if s.shops == nil {
		return domain.Shop{}, fmt.Errorf("shop repository is not configured")
	}

	existing, err := s.shops.List(ctx, repository.ShopListFilter{OwnerUserID: strings.TrimSpace(input.OwnerUserID)})
	if err != nil {
		return domain.Shop{}, err
	}
	for _, shop := range existing {
		if shop.Status != ShopStatusDeleted {
			return domain.Shop{}, ErrShopAlreadyExists
		}
	}
	now := s.now().UTC()
	shop := domain.Shop{
		ShopID:      uuid.NewString(),
		OwnerUserID: strings.TrimSpace(input.OwnerUserID),
		Name:        strings.TrimSpace(input.Name),
		Description: strings.TrimSpace(input.Description),
		Address:     strings.TrimSpace(input.Address),
		Phone:       strings.TrimSpace(input.Phone),
		Zalo:        strings.TrimSpace(input.Zalo),
		OpenHours:   strings.TrimSpace(input.OpenHours),
		Latitude:    input.Latitude,
		Longitude:   input.Longitude,
		Status:      ShopStatusActive,
		Version:     1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if s.shopIntegrity != nil {
		prepared, err := s.shopIntegrity.PrepareShop(shop)
		if err != nil {
			return domain.Shop{}, err
		}
		shop = prepared
	}

	if err := s.shops.Save(ctx, shop); err != nil {
		return domain.Shop{}, err
	}
	if err := s.logMutation(ctx, input.OwnerUserID, "shop", shop.ShopID, shop.Version, "shop.created", audit.MutationPayload{
		After: shop,
	}, "created", ""); err != nil {
		return domain.Shop{}, err
	}

	return shop, nil
}

func (s *Service) Update(ctx context.Context, input UpdateInput) (domain.Shop, error) {
	if strings.TrimSpace(input.ShopID) == "" {
		return domain.Shop{}, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if err := validate(input.OwnerUserID, input.Name, input.Address, input.Latitude, input.Longitude); err != nil {
		return domain.Shop{}, err
	}
	reason, err := validateChangeReason(input.ChangeReason)
	if err != nil {
		return domain.Shop{}, err
	}
	if s.shops == nil {
		return domain.Shop{}, fmt.Errorf("shop repository is not configured")
	}

	existing, err := s.shops.GetByID(ctx, input.ShopID)
	if err != nil {
		return domain.Shop{}, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	before := existing
	if existing.ShopID == "" {
		return domain.Shop{}, ErrNotFound
	}
	if existing.OwnerUserID != strings.TrimSpace(input.OwnerUserID) {
		return domain.Shop{}, ErrForbidden
	}
	if existing.Status == ShopStatusDeleted {
		return domain.Shop{}, ErrNotFound
	}
	if strings.TrimSpace(existing.Status) != "" && existing.Status != ShopStatusActive {
		return domain.Shop{}, ErrForbidden
	}
	if input.ExpectedVersion <= 0 || existing.Version != input.ExpectedVersion {
		return domain.Shop{}, ErrVersionConflict
	}

	existing.Name = strings.TrimSpace(input.Name)
	existing.Description = strings.TrimSpace(input.Description)
	existing.Address = strings.TrimSpace(input.Address)
	existing.Phone = strings.TrimSpace(input.Phone)
	existing.Zalo = strings.TrimSpace(input.Zalo)
	existing.OpenHours = strings.TrimSpace(input.OpenHours)
	existing.Latitude = input.Latitude
	existing.Longitude = input.Longitude
	existing.CommentModeration = input.CommentModeration
	existing.Version++
	existing.UpdatedAt = s.now().UTC()
	if s.shopIntegrity != nil {
		prepared, prepErr := s.shopIntegrity.PrepareShop(existing)
		if prepErr != nil {
			return domain.Shop{}, prepErr
		}
		existing = prepared
	}

	if err := s.shops.Save(ctx, existing); err != nil {
		return domain.Shop{}, err
	}
	if err := s.logMutation(ctx, input.OwnerUserID, "shop", existing.ShopID, existing.Version, "shop.updated", audit.MutationPayload{
		Before: before,
		After:  existing,
	}, "updated", reason); err != nil {
		return domain.Shop{}, err
	}

	return existing, nil
}

func (s *Service) Delete(ctx context.Context, input DeleteInput) (domain.Shop, error) {
	reason, err := validateChangeReason(input.ChangeReason)
	if err != nil {
		return domain.Shop{}, err
	}
	if strings.TrimSpace(input.ShopID) == "" {
		return domain.Shop{}, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if strings.TrimSpace(input.OwnerUserID) == "" {
		return domain.Shop{}, fmt.Errorf("%w: ownerUserId is required", ErrInvalidShop)
	}
	if s.shops == nil {
		return domain.Shop{}, fmt.Errorf("shop repository is not configured")
	}

	existing, err := s.shops.GetByID(ctx, input.ShopID)
	if err != nil {
		return domain.Shop{}, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	before := existing
	if existing.ShopID == "" || existing.Status == ShopStatusDeleted {
		return domain.Shop{}, ErrNotFound
	}
	if existing.OwnerUserID != strings.TrimSpace(input.OwnerUserID) {
		return domain.Shop{}, ErrForbidden
	}
	if input.ExpectedVersion <= 0 || existing.Version != input.ExpectedVersion {
		return domain.Shop{}, ErrVersionConflict
	}

	existing.Status = ShopStatusDeleted
	existing.Version++
	existing.UpdatedAt = s.now().UTC()
	if s.shopIntegrity != nil {
		prepared, prepErr := s.shopIntegrity.PrepareShop(existing)
		if prepErr != nil {
			return domain.Shop{}, prepErr
		}
		existing = prepared
	}
	if err := s.shops.Save(ctx, existing); err != nil {
		return domain.Shop{}, err
	}
	if err := s.logMutation(ctx, input.OwnerUserID, "shop", existing.ShopID, existing.Version, "shop.deleted", audit.MutationPayload{
		Before: before,
		After:  existing,
	}, "deleted", reason); err != nil {
		return domain.Shop{}, err
	}
	return existing, nil
}

func (s *Service) Moderate(ctx context.Context, input ModerateInput) (domain.Shop, error) {
	if strings.TrimSpace(input.ShopID) == "" {
		return domain.Shop{}, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if strings.TrimSpace(input.ModeratorUserID) == "" {
		return domain.Shop{}, fmt.Errorf("%w: moderatorUserId is required", ErrInvalidShop)
	}
	status := strings.TrimSpace(input.Status)
	if !isAllowedModerationStatus(status) {
		return domain.Shop{}, fmt.Errorf("%w: unsupported moderation status", ErrInvalidShop)
	}
	if s.shops == nil || s.users == nil {
		return domain.Shop{}, fmt.Errorf("shop moderation dependencies are not configured")
	}
	if err := s.ensureAdmin(ctx, input.ModeratorUserID); err != nil {
		return domain.Shop{}, err
	}

	existing, err := s.shops.GetByID(ctx, input.ShopID)
	if err != nil {
		return domain.Shop{}, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	before := existing
	if input.ExpectedVersion <= 0 || existing.Version != input.ExpectedVersion {
		return domain.Shop{}, ErrVersionConflict
	}

	now := s.now().UTC()
	existing.Status = status
	existing.Version++
	existing.ModeratedByUserID = strings.TrimSpace(input.ModeratorUserID)
	existing.ModerationNote = strings.TrimSpace(input.ModerationNote)
	existing.ModeratedAt = &now
	existing.UpdatedAt = now
	if s.shopIntegrity != nil {
		prepared, prepErr := s.shopIntegrity.PrepareShop(existing)
		if prepErr != nil {
			return domain.Shop{}, prepErr
		}
		existing = prepared
	}

	if err := s.shops.Save(ctx, existing); err != nil {
		return domain.Shop{}, err
	}
	if err := s.logMutation(ctx, input.ModeratorUserID, "shop", existing.ShopID, existing.Version, "shop.moderated", audit.MutationPayload{
		Before: before,
		After:  existing,
	}, "moderated", existing.ModerationNote); err != nil {
		return domain.Shop{}, err
	}
	notificationsvc.Notify(ctx, s.notifier, notificationsvc.CreateInput{
		UserID:       existing.OwnerUserID,
		Kind:         domain.NotificationShopModerated,
		Title:        fmt.Sprintf("Cửa hàng %q: %s", existing.Name, vietnameseShopStatus(existing.Status)),
		Body:         existing.ModerationNote,
		ResourceType: "shop",
		ResourceID:   existing.ShopID,
	})

	return existing, nil
}

func (s *Service) GetByID(ctx context.Context, shopID string) (ShopView, error) {
	if strings.TrimSpace(shopID) == "" {
		return ShopView{}, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if s.shops == nil {
		return ShopView{}, fmt.Errorf("shop repository is not configured")
	}
	shop, err := s.shops.GetByID(ctx, strings.TrimSpace(shopID))
	if err != nil {
		return ShopView{}, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	if shop.Status != ShopStatusActive {
		return ShopView{}, ErrNotFound
	}

	return s.buildShopView(ctx, shop)
}

func (s *Service) AdminGetByID(ctx context.Context, actorUserID, shopID string) (ShopView, error) {
	if strings.TrimSpace(shopID) == "" {
		return ShopView{}, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if s.shops == nil || s.users == nil {
		return ShopView{}, fmt.Errorf("shop admin dependencies are not configured")
	}
	if err := s.ensureAdmin(ctx, actorUserID); err != nil {
		return ShopView{}, err
	}
	shop, err := s.shops.GetByID(ctx, strings.TrimSpace(shopID))
	if err != nil || shop.ShopID == "" {
		return ShopView{}, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	return s.buildShopView(ctx, shop)
}

func (s *Service) GetMine(ctx context.Context, ownerUserID string) (ShopView, error) {
	ownerUserID = strings.TrimSpace(ownerUserID)
	if ownerUserID == "" {
		return ShopView{}, ErrInvalidShop
	}
	items, err := s.shops.List(ctx, repository.ShopListFilter{OwnerUserID: ownerUserID})
	if err != nil {
		return ShopView{}, err
	}
	for _, shop := range items {
		if shop.Status != ShopStatusDeleted {
			return s.buildShopView(ctx, shop)
		}
	}
	return ShopView{}, ErrNotFound
}

func (s *Service) Review(ctx context.Context, input ReviewInput) (domain.ShopReview, error) {
	if strings.TrimSpace(input.ShopID) == "" {
		return domain.ShopReview{}, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if strings.TrimSpace(input.ReviewerUserID) == "" {
		return domain.ShopReview{}, fmt.Errorf("%w: reviewerUserId is required", ErrInvalidShop)
	}
	if input.Rating < 1 || input.Rating > 5 {
		return domain.ShopReview{}, fmt.Errorf("%w: rating must be between 1 and 5", ErrInvalidShop)
	}
	if s.shops == nil || s.reviews == nil {
		return domain.ShopReview{}, fmt.Errorf("shop review dependencies are not configured")
	}

	shop, err := s.shops.GetByID(ctx, strings.TrimSpace(input.ShopID))
	if err != nil {
		return domain.ShopReview{}, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	if shop.Status != ShopStatusActive {
		return domain.ShopReview{}, fmt.Errorf("%w: shop is not open for reviews", ErrInvalidShop)
	}
	if strings.TrimSpace(shop.OwnerUserID) != "" && strings.TrimSpace(shop.OwnerUserID) == strings.TrimSpace(input.ReviewerUserID) {
		return domain.ShopReview{}, ErrForbidden
	}

	now := s.now().UTC()
	existing, err := s.reviews.GetByShopAndUser(ctx, strings.TrimSpace(input.ShopID), strings.TrimSpace(input.ReviewerUserID))
	if err != nil {
		return domain.ShopReview{}, err
	}
	if existing.ReviewID != "" {
		// Checked before the version, and before anything is written: being
		// early is a matter of timing, not of holding a stale version, and
		// answering "conflict" to someone who is simply too soon sends them
		// off to reload a screen that was never out of date.
		if wait := existing.UpdatedAt.Add(reviewCooldown).Sub(now); wait > 0 {
			return domain.ShopReview{}, domain.RateLimitedError{RetryAfter: wait}
		}
		if existing.Version != input.ExpectedVersion {
			return domain.ShopReview{}, ErrVersionConflict
		}
		before := existing
		existing.Rating = input.Rating
		existing.Comment = strings.TrimSpace(input.Comment)
		existing.ImageURLs = append([]string(nil), input.ImageURLs...)
		existing.Status = ReviewStatusActive
		existing.Version++
		existing.UpdatedAt = now
		if err := s.reviews.Save(ctx, existing); err != nil {
			return domain.ShopReview{}, err
		}
		if err := s.logMutation(ctx, input.ReviewerUserID, "shop_review", existing.ReviewID, existing.Version, "shop_review.updated", audit.MutationPayload{
			Before: before,
			After:  existing,
		}, "updated", ""); err != nil {
			return domain.ShopReview{}, err
		}
		return existing, nil
	}

	review := domain.ShopReview{
		ReviewID:       uuid.NewString(),
		ShopID:         strings.TrimSpace(input.ShopID),
		ReviewerUserID: strings.TrimSpace(input.ReviewerUserID),
		Rating:         input.Rating,
		Comment:        strings.TrimSpace(input.Comment),
		ImageURLs:      append([]string(nil), input.ImageURLs...),
		Status:         ReviewStatusActive,
		Version:        1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.reviews.Save(ctx, review); err != nil {
		return domain.ShopReview{}, err
	}
	if err := s.logMutation(ctx, input.ReviewerUserID, "shop_review", review.ReviewID, review.Version, "shop_review.created", audit.MutationPayload{
		After: review,
	}, "created", ""); err != nil {
		return domain.ShopReview{}, err
	}
	return review, nil
}

func (s *Service) DeleteReview(ctx context.Context, input DeleteReviewInput) (domain.ShopReview, error) {
	if strings.TrimSpace(input.ShopID) == "" {
		return domain.ShopReview{}, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if strings.TrimSpace(input.ReviewerUserID) == "" {
		return domain.ShopReview{}, fmt.Errorf("%w: reviewerUserId is required", ErrInvalidShop)
	}
	if input.ExpectedVersion <= 0 {
		return domain.ShopReview{}, ErrVersionConflict
	}
	if s.reviews == nil {
		return domain.ShopReview{}, fmt.Errorf("shop review repository is not configured")
	}
	existing, err := s.reviews.GetByShopAndUser(ctx, strings.TrimSpace(input.ShopID), strings.TrimSpace(input.ReviewerUserID))
	if err != nil || existing.ReviewID == "" || existing.Status != ReviewStatusActive {
		return domain.ShopReview{}, ErrNotFound
	}
	if existing.Version != input.ExpectedVersion {
		return domain.ShopReview{}, ErrVersionConflict
	}

	before := existing
	existing.Status = ShopStatusDeleted
	existing.Version++
	existing.UpdatedAt = s.now().UTC()
	if err := s.reviews.Save(ctx, existing); err != nil {
		return domain.ShopReview{}, err
	}
	if err := s.logMutation(ctx, input.ReviewerUserID, "shop_review", existing.ReviewID, existing.Version, "shop_review.deleted", audit.MutationPayload{
		Before: before,
		After:  existing,
	}, "deleted", ""); err != nil {
		return domain.ShopReview{}, err
	}
	return existing, nil
}

func (s *Service) logMutation(ctx context.Context, actorUserID, resourceType, resourceID string, resourceVersion int, action string, payload any, status, reason string) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Log(ctx, audit.Input{
		ActorUserID:     strings.TrimSpace(actorUserID),
		ResourceType:    resourceType,
		ResourceID:      resourceID,
		ResourceVersion: resourceVersion,
		Action:          action,
		Status:          status,
		Reason:          strings.TrimSpace(reason),
		Payload:         payload,
	})
}

// ReviewView is a review plus the reviewer's display name.
//
// The API used to return reviewerUserId and nothing else, so the app had no
// name to print and labelled every single review with a generic "a shopper".
type ReviewView struct {
	Review       domain.ShopReview
	ReviewerName string
}

func (s *Service) ListReviews(ctx context.Context, shopID string) ([]ReviewView, error) {
	if strings.TrimSpace(shopID) == "" {
		return nil, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if s.reviews == nil {
		return nil, fmt.Errorf("shop review repository is not configured")
	}
	reviews, err := s.reviews.ListByShopID(ctx, strings.TrimSpace(shopID))
	if err != nil {
		return nil, err
	}

	// One lookup per reviewer, cached: a shop accepts one review per account,
	// but the same person shows up across pages of a long list.
	names := make(map[string]string)
	active := make([]ReviewView, 0, len(reviews))
	for _, review := range reviews {
		if review.Status != ReviewStatusActive {
			continue
		}
		active = append(active, ReviewView{
			Review:       review,
			ReviewerName: s.reviewerName(ctx, names, review.ReviewerUserID),
		})
	}
	return active, nil
}

// reviewerName resolves a display name, or "" when it cannot. A missing name is
// not an error worth failing the whole list over — the app falls back to a
// generic label for exactly this case.
func (s *Service) reviewerName(ctx context.Context, cache map[string]string, userID string) string {
	userID = strings.TrimSpace(userID)
	if userID == "" || s.users == nil {
		return ""
	}
	if name, ok := cache[userID]; ok {
		return name
	}
	name := ""
	if user, err := s.users.GetByID(ctx, userID); err == nil {
		name = strings.TrimSpace(user.DisplayName)
	}
	cache[userID] = name
	return name
}

func (s *Service) List(ctx context.Context, input ListInput) (ListResult, error) {
	if s.shops == nil {
		return ListResult{}, fmt.Errorf("shop repository is not configured")
	}

	page, pageSize := normalizePagination(input.Page, input.PageSize)
	filter := repository.ShopListFilter{
		OwnerUserID: strings.TrimSpace(input.OwnerUserID),
	}
	if input.IncludeAllStatuses {
		if strings.TrimSpace(input.ActorUserID) == "" {
			return ListResult{}, ErrAdminRequired
		}
		if s.users == nil {
			return ListResult{}, fmt.Errorf("user repository is not configured")
		}
		if err := s.ensureAdmin(ctx, input.ActorUserID); err != nil {
			return ListResult{}, err
		}
		filter.Status = strings.TrimSpace(input.Status)
	} else {
		status := strings.TrimSpace(input.Status)
		if status == "" {
			filter.Status = ShopStatusActive
		} else {
			if status != ShopStatusActive {
				return ListResult{}, fmt.Errorf("%w: public shop listing only supports active status", ErrInvalidShop)
			}
			filter.Status = status
		}
	}

	shops, err := s.shops.List(ctx, filter)
	if err != nil {
		return ListResult{}, err
	}

	query := strings.ToLower(strings.TrimSpace(input.Query))
	near := input.Near
	byDistance := near.Valid()

	filtered := make([]domain.Shop, 0, len(shops))
	distances := make(map[string]float64, len(shops))
	for _, shop := range shops {
		if query != "" && !matchesQuery(shop, query) {
			continue
		}
		if byDistance {
			// A shop saved without coordinates sits at (0, 0) in the Atlantic;
			// measuring to it would place it thousands of kilometres away and
			// silently drop it, so it is excluded from a location search
			// rather than answered wrongly.
			if shop.Latitude == 0 && shop.Longitude == 0 {
				continue
			}
			km := DistanceKm(near.Latitude, near.Longitude, shop.Latitude, shop.Longitude)
			if km > near.RadiusKm {
				continue
			}
			distances[shop.ShopID] = km
		}
		filtered = append(filtered, shop)
	}

	if byDistance {
		sort.Slice(filtered, func(i, j int) bool {
			return distances[filtered[i].ShopID] < distances[filtered[j].ShopID]
		})
	} else {
		sort.Slice(filtered, func(i, j int) bool {
			return filtered[i].UpdatedAt.After(filtered[j].UpdatedAt)
		})
	}

	total := len(filtered)
	start := (page - 1) * pageSize
	if start >= total {
		return ListResult{
			Items:    []ShopView{},
			Page:     page,
			PageSize: pageSize,
			Total:    total,
			HasNext:  false,
		}, nil
	}

	end := start + pageSize
	if end > total {
		end = total
	}

	pageItems := filtered[start:end]
	items := make([]ShopView, 0, len(pageItems))
	for _, shop := range pageItems {
		view, err := s.buildShopView(ctx, shop)
		if err != nil {
			return ListResult{}, err
		}
		if byDistance {
			km := distances[shop.ShopID]
			view.DistanceKm = &km
		}
		items = append(items, view)
	}

	return ListResult{
		Items:    items,
		Page:     page,
		PageSize: pageSize,
		Total:    total,
		HasNext:  end < total,
	}, nil
}

// GetPledgeByBundleID resolves the lot code printed on a label.
//
// Public on purpose: a label on a crate is read by whoever is holding the
// crate, and the point of printing it is that they do not need an account to
// see what the seller committed to.
func (s *Service) GetPledgeByBundleID(ctx context.Context, bundleID string) (domain.Pledge, error) {
	code := strings.TrimSpace(bundleID)
	if code == "" {
		return domain.Pledge{}, fmt.Errorf("%w: bundleId is required", ErrInvalidShop)
	}
	if s.pledges == nil {
		return domain.Pledge{}, fmt.Errorf("pledge repository is not configured")
	}
	pledge, err := s.pledges.GetByBundleID(ctx, code)
	if err != nil {
		return domain.Pledge{}, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	// A label outlives the shop it was printed for, so a deleted shop has to
	// read as gone rather than quietly serving its last pledge.
	if s.shops != nil {
		shop, err := s.shops.GetByID(ctx, pledge.ShopID)
		if err != nil || shop.Status == ShopStatusDeleted {
			return domain.Pledge{}, ErrNotFound
		}
	}
	return pledge, nil
}

func (s *Service) ListPledges(ctx context.Context, input PledgeHistoryInput) ([]domain.Pledge, error) {
	shopID := strings.TrimSpace(input.ShopID)
	if shopID == "" {
		return nil, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if s.shops == nil {
		return nil, fmt.Errorf("shop repository is not configured")
	}
	if s.pledges == nil {
		return nil, fmt.Errorf("pledge repository is not configured")
	}

	shop, err := s.shops.GetByID(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	if shop.Status == ShopStatusDeleted {
		return nil, ErrNotFound
	}

	pledges, err := s.pledges.ListByShopID(ctx, shopID)
	if err != nil {
		return nil, err
	}

	productID := strings.TrimSpace(input.ProductID)
	category := strings.TrimSpace(input.Category)
	filtered := make([]domain.Pledge, 0, len(pledges))
	for _, pledge := range pledges {
		if productID != "" && pledge.ProductID != productID {
			continue
		}
		if category != "" && !strings.EqualFold(strings.TrimSpace(pledge.Category), category) {
			continue
		}
		filtered = append(filtered, pledge)
	}

	return filtered, nil
}

func (s *Service) GetPledgeIntegrity(ctx context.Context, input PledgeIntegrityInput) (PledgeIntegrityView, error) {
	pledge, err := s.loadPledgeForIntegrity(ctx, input)
	if err != nil {
		return PledgeIntegrityView{}, err
	}
	return s.getPledgeIntegrityForPledge(ctx, pledge, input.DataHash)
}

func (s *Service) getPledgeIntegrityForPledge(ctx context.Context, pledge domain.Pledge, providedDataHash string) (PledgeIntegrityView, error) {
	view := PledgeIntegrityView{
		PledgeID:          pledge.PledgeID,
		ShopID:            pledge.ShopID,
		DataHash:          pledge.DataHash,
		ChainTxHash:       pledge.ChainTxHash,
		ChainBlockNumber:  pledge.ChainBlockNumber,
		ChainAnchorStatus: pledge.ChainAnchorStatus,
		ChainAnchorTime:   pledge.ChainAnchorTime,
		IntegrityStatus:   pledge.IntegrityStatus,
	}
	if s.integrity == nil {
		return view, nil
	}
	if strings.TrimSpace(providedDataHash) != "" {
		return s.integrity.VerifyPledgeHash(ctx, pledge, providedDataHash)
	}
	return s.integrity.GetPledgeIntegrity(ctx, pledge)
}

func (s *Service) loadPledgeForIntegrity(ctx context.Context, input PledgeIntegrityInput) (domain.Pledge, error) {
	if strings.TrimSpace(input.ShopID) == "" {
		return domain.Pledge{}, fmt.Errorf("%w: shopId is required", ErrInvalidShop)
	}
	if strings.TrimSpace(input.PledgeID) == "" {
		return domain.Pledge{}, fmt.Errorf("%w: pledgeId is required", ErrInvalidShop)
	}
	if s.pledges == nil {
		return domain.Pledge{}, fmt.Errorf("pledge repository is not configured")
	}

	pledge, err := s.pledges.GetByID(ctx, strings.TrimSpace(input.PledgeID))
	if err != nil {
		return domain.Pledge{}, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	if pledge.PledgeID == "" || pledge.ShopID != strings.TrimSpace(input.ShopID) {
		return domain.Pledge{}, ErrNotFound
	}
	return pledge, nil
}

func (s *Service) GetPledgeProof(ctx context.Context, input PledgeIntegrityInput) (PledgeProofBundle, error) {
	pledge, err := s.loadPledgeForIntegrity(ctx, input)
	if err != nil {
		return PledgeProofBundle{}, err
	}

	integrityView, err := s.getPledgeIntegrityForPledge(ctx, pledge, input.DataHash)
	if err != nil {
		return PledgeProofBundle{}, err
	}

	return buildProofBundle(pledge, integrityView), nil
}

func (s *Service) ReanchorPledgeIntegrity(ctx context.Context, input ModeratePledgeIntegrityInput) (domain.Pledge, error) {
	if err := s.ensureAdmin(ctx, input.ActorUserID); err != nil {
		return domain.Pledge{}, err
	}
	if input.ExpectedVersion <= 0 {
		return domain.Pledge{}, ErrVersionConflict
	}
	if s.pledges == nil || s.integrity == nil {
		return domain.Pledge{}, fmt.Errorf("pledge integrity dependencies are not configured")
	}
	pledge, err := s.pledges.GetByID(ctx, strings.TrimSpace(input.PledgeID))
	if err != nil || pledge.PledgeID == "" || pledge.ShopID != strings.TrimSpace(input.ShopID) {
		return domain.Pledge{}, ErrNotFound
	}
	if pledge.Version != input.ExpectedVersion {
		return domain.Pledge{}, ErrVersionConflict
	}
	before := pledge
	updated, err := s.integrity.ReanchorPledge(ctx, pledge)
	if err != nil {
		return domain.Pledge{}, err
	}
	if err := s.pledges.Save(ctx, updated); err != nil {
		return domain.Pledge{}, err
	}
	if s.audit != nil {
		_ = s.audit.Log(ctx, audit.Input{
			ActorUserID:     input.ActorUserID,
			ResourceType:    "pledge",
			ResourceID:      updated.PledgeID,
			ResourceVersion: updated.Version,
			Action:          "pledge.reanchored",
			Status:          updated.IntegrityStatus,
			Payload:         audit.MutationPayload{Before: before, After: updated},
		})
	}
	return updated, nil
}

func (s *Service) RevokePledgeIntegrity(ctx context.Context, input ModeratePledgeIntegrityInput) (domain.Pledge, error) {
	if err := s.ensureAdmin(ctx, input.ActorUserID); err != nil {
		return domain.Pledge{}, err
	}
	if input.ExpectedVersion <= 0 {
		return domain.Pledge{}, ErrVersionConflict
	}
	if s.pledges == nil || s.integrity == nil {
		return domain.Pledge{}, fmt.Errorf("pledge integrity dependencies are not configured")
	}
	pledge, err := s.pledges.GetByID(ctx, strings.TrimSpace(input.PledgeID))
	if err != nil || pledge.PledgeID == "" || pledge.ShopID != strings.TrimSpace(input.ShopID) {
		return domain.Pledge{}, ErrNotFound
	}
	if pledge.Version != input.ExpectedVersion {
		return domain.Pledge{}, ErrVersionConflict
	}
	before := pledge
	updated, err := s.integrity.RevokePledge(ctx, pledge)
	if err != nil {
		return domain.Pledge{}, err
	}
	if err := s.pledges.Save(ctx, updated); err != nil {
		return domain.Pledge{}, err
	}
	if s.audit != nil {
		_ = s.audit.Log(ctx, audit.Input{
			ActorUserID:     input.ActorUserID,
			ResourceType:    "pledge",
			ResourceID:      updated.PledgeID,
			ResourceVersion: updated.Version,
			Action:          "pledge.revoked",
			Status:          updated.IntegrityStatus,
			Payload:         audit.MutationPayload{Before: before, After: updated},
		})
	}
	return updated, nil
}

func (s *Service) buildShopView(ctx context.Context, shop domain.Shop) (ShopView, error) {
	shopView := ShopView{Shop: shop}
	var pledges []domain.Pledge
	var reviews []domain.ShopReview
	var checks []domain.BuyerCheck
	var allPledges []domain.Pledge
	if s.pledges != nil {
		var err error
		allPledges, err = s.pledges.ListByShopID(ctx, shop.ShopID)
		if err != nil {
			return ShopView{}, err
		}
		pledges = make([]domain.Pledge, 0, len(allPledges))
		for _, pledge := range allPledges {
			if pledge.IntegrityStatus == "mismatch_detected" || pledge.IntegrityStatus == "revoked" {
				continue
			}
			pledges = append(pledges, pledge)
		}
		if len(pledges) > 0 {
			latest := pledges[0]
			lastCommittedAt := pledgeActivityTime(latest)
			shopView.TrustSummary = TrustSummary{
				HasPledges:         true,
				PledgeCount:        len(pledges),
				LatestPledgeID:     latest.PledgeID,
				LatestPledgeStatus: latest.Status,
				LatestScore:        latest.Score,
				LatestCategory:     latest.Category,
				LatestConfidence:   latest.Confidence,
				LastCommittedAt:    &lastCommittedAt,
			}
		}
	}
	if s.reviews != nil {
		allReviews, err := s.reviews.ListByShopID(ctx, shop.ShopID)
		if err != nil {
			return ShopView{}, err
		}
		reviews = make([]domain.ShopReview, 0, len(allReviews))
		for _, review := range allReviews {
			if review.Status != "" && review.Status != ReviewStatusActive {
				continue
			}
			reviews = append(reviews, review)
		}
		if len(reviews) > 0 {
			totalRating := 0
			for _, review := range reviews {
				totalRating += review.Rating
			}
			shopView.RatingSummary = RatingSummary{
				RatingCount:   len(reviews),
				AverageRating: float64(totalRating) / float64(len(reviews)),
			}
		}
	}
	if s.checks != nil {
		var err error
		checks, err = s.checks.ListByShopID(ctx, shop.ShopID)
		if err != nil {
			return ShopView{}, err
		}
	}
	var comments []domain.ProductComment
	if s.comments != nil {
		var err error
		comments, err = s.comments.List(ctx, repository.ProductCommentListFilter{ShopID: shop.ShopID})
		if err != nil {
			return ShopView{}, err
		}
	}
	applyTrustScore(&shopView.TrustSummary, shopView.RatingSummary, allPledges, reviews, checks, shop.CommentModeration, comments)
	return shopView, nil
}

// v3 added the comment component and took the weight for it out of the review
// and buyer-check shares. Scores computed under v2 are not comparable, which is
// why the version travels with every summary.
const trustScoreFormulaVersion = "trust_score_v3"

func applyTrustScore(summary *TrustSummary, rating RatingSummary, pledges []domain.Pledge, reviews []domain.ShopReview, checks []domain.BuyerCheck, moderationOn bool, comments []domain.ProductComment) {
	// Exclude pledges that failed on-chain integrity verification or were revoked
	// so tampered/revoked commitments cannot inflate a shop's trust score.
	integrityIssues := 0
	validPledges := make([]domain.Pledge, 0, len(pledges))
	for _, pledge := range pledges {
		if pledge.IntegrityStatus == "mismatch_detected" || pledge.IntegrityStatus == "revoked" {
			integrityIssues++
			continue
		}
		validPledges = append(validPledges, pledge)
	}
	pledges = validPledges

	// Drop pending and admin-rejected checks upfront so rejected or unscored
	// checks never inflate BuyerCheckCount, CoverageScore, or RecencyScore.
	pendingChecks := 0
	scoredChecks := make([]domain.BuyerCheck, 0, len(checks))
	for _, check := range checks {
		if check.Status == buyerCheckStatusPendingReview {
			pendingChecks++
			continue
		}
		if check.Status == "rejected" {
			continue
		}
		scoredChecks = append(scoredChecks, check)
	}
	checks = scoredChecks

	pledgeScore, pledgeReasons := calculatePledgeTrustScore(pledges)
	reviewScore, reviewReasons := calculateReviewTrustScore(rating, len(reviews))
	buyerCheckScore, trustedChecks, highRiskChecks, checkReasons := calculateBuyerCheckTrustScore(checks)
	consistencyScore, consistencyReasons := calculateConsistencyScore(pledges, checks)
	recencyScore, recencyReasons := calculateRecencyScore(pledges, reviews, checks)
	coverageScore, coverageReasons := calculateCoverageScore(pledges, reviews, checks)
	commentScore, commentCounts, commentReasons := calculateCommentTrustScore(moderationOn, comments)

	hasSignals := len(pledges) > 0 || len(reviews) > 0 || len(checks) > 0 || commentCounts.total() > 0
	weights := []weightedTrustComponent{
		{score: pledgeScore, weight: 0.30, available: len(pledges) > 0},
		{score: reviewScore, weight: 0.15, available: len(reviews) > 0},
		{score: buyerCheckScore, weight: 0.15, available: len(checks) > 0},
		{score: commentScore, weight: 0.10, available: commentCounts.total() > 0},
		{score: consistencyScore, weight: 0.15, available: len(pledges) > 0 || len(checks) > 0},
		{score: recencyScore, weight: 0.10, available: len(pledges) > 0 || len(reviews) > 0 || len(checks) > 0},
		{score: coverageScore, weight: 0.05, available: hasSignals},
	}

	score, reasons := weightedTrustScore(weights)
	reasons = append(reasons, pledgeReasons...)
	reasons = append(reasons, reviewReasons...)
	reasons = append(reasons, checkReasons...)
	reasons = append(reasons, consistencyReasons...)
	reasons = append(reasons, recencyReasons...)
	reasons = append(reasons, coverageReasons...)
	reasons = append(reasons, commentReasons...)

	summary.Score = round(score, 1)
	if !hasSignals {
		summary.Score = 0
		summary.Grade = "new"
	} else {
		summary.Grade = trustGrade(summary.Score)
	}
	summary.FormulaVersion = trustScoreFormulaVersion
	summary.PledgeScore = round(pledgeScore, 1)
	summary.ReviewScore = round(reviewScore, 1)
	summary.BuyerCheckScore = round(buyerCheckScore, 1)
	summary.ConsistencyScore = round(consistencyScore, 1)
	summary.RecencyScore = round(recencyScore, 1)
	summary.CoverageScore = round(coverageScore, 1)
	summary.CommentScore = round(commentScore, 1)
	summary.CommentModeration = moderationOn
	summary.CommentCount = commentCounts.approved
	summary.CommentPendingCount = commentCounts.pending
	summary.CommentRejectedCount = commentCounts.rejected
	if pendingChecks > 0 {
		reasons = append(reasons, "buyer_checks_awaiting_ai_review")
	}
	if integrityIssues > 0 {
		reasons = append(reasons, "pledge_integrity_issue")
	}

	summary.BuyerCheckCount = len(checks)
	summary.PendingCheckCount = pendingChecks
	summary.TrustedCheckCount = trustedChecks
	summary.HighRiskCheckCount = highRiskChecks
	summary.Reasons = uniqueStrings(reasons)
}

type weightedTrustComponent struct {
	score     float64
	weight    float64
	available bool
}

func weightedTrustScore(components []weightedTrustComponent) (float64, []string) {
	totalWeight := 0.0
	total := 0.0
	reasons := make([]string, 0, 3)
	for _, component := range components {
		if !component.available {
			continue
		}
		total += component.score * component.weight
		totalWeight += component.weight
	}
	if totalWeight == 0 {
		return 50, []string{"insufficient_trust_data"}
	}
	if totalWeight < 1 {
		reasons = append(reasons, "partial_trust_data")
	}
	return clamp(total/totalWeight, 0, 100), reasons
}

func calculatePledgeTrustScore(pledges []domain.Pledge) (float64, []string) {
	if len(pledges) == 0 {
		return 50, []string{"no_seller_pledges"}
	}

	total := 0.0
	totalWeight := 0.0
	lowConfidence := 0
	for _, pledge := range pledges {
		scoreComponent := clamp(pledge.Score*10, 0, 100)
		confidenceComponent := clamp(pledge.Confidence*100, 0, 100)
		weight := recencyWeight(pledgeActivityTime(pledge))
		total += (scoreComponent*0.7 + confidenceComponent*0.3) * weight
		totalWeight += weight
		if pledge.Confidence < 0.60 {
			lowConfidence++
		}
	}

	reasons := make([]string, 0, 2)
	if len(pledges) >= 3 {
		reasons = append(reasons, "seller_has_pledge_history")
	}
	if lowConfidence > 0 {
		reasons = append(reasons, "some_pledges_low_confidence")
	}
	return total / totalWeight, reasons
}

type commentCounts struct {
	approved int
	pending  int
	rejected int
}

func (c commentCounts) total() int { return c.approved + c.pending + c.rejected }

// calculateCommentTrustScore turns product comments into a trust component.
//
// Two things are being measured. Volume is the easy half: comments can only be
// written by someone who checked the product at the stall, so five of them is
// five people who showed up and said something on the record.
//
// Openness is the half the shop controls. With moderation off, everything
// written is published and there is nothing to discount. With it on, the shop
// decides what a buyer gets to read, and the component is scaled by the share
// that actually made it through - a stall that publishes four comments and
// buries six scores as a stall that publishes four out of ten, not as one with
// four happy customers. Holding a comment back costs the same as rejecting it
// while it is held: silence and refusal read identically to the buyer standing
// there.
//
// A shop with moderation on and nothing written yet is not penalised. There is
// no evidence either way, and inventing a number for it would be the same sin
// as inventing a rating.
func calculateCommentTrustScore(moderationOn bool, comments []domain.ProductComment) (float64, commentCounts, []string) {
	counts := commentCounts{}
	for _, comment := range comments {
		switch comment.Status {
		case "approved":
			counts.approved++
		case "pending":
			counts.pending++
		case "rejected":
			counts.rejected++
		}
	}

	reasons := []string{}
	if moderationOn {
		reasons = append(reasons, "comment_moderation_on")
	}
	if counts.total() == 0 {
		if moderationOn {
			reasons = append(reasons, "comment_moderation_untested")
		} else {
			reasons = append(reasons, "no_product_comments")
		}
		return 50, counts, reasons
	}

	volume := clamp(float64(counts.approved)*20, 0, 100)
	openness := 100.0
	if moderationOn {
		withheld := counts.pending + counts.rejected
		openness = clamp(float64(counts.approved)/float64(counts.total())*100, 0, 100)
		if withheld > 0 {
			reasons = append(reasons, "comments_withheld")
		}
	}
	score := clamp(openness*0.6+volume*0.4, 0, 100)

	if counts.approved >= 5 {
		reasons = append(reasons, "several_verified_comments")
	} else if counts.approved > 0 {
		reasons = append(reasons, "few_verified_comments")
	} else {
		reasons = append(reasons, "no_published_comments")
	}
	return score, counts, reasons
}

func calculateReviewTrustScore(rating RatingSummary, reviewCount int) (float64, []string) {
	if reviewCount == 0 {
		return 50, []string{"no_customer_reviews"}
	}

	score := clamp(rating.AverageRating/5*100, 0, 100)
	reasons := []string{}
	if reviewCount >= 5 {
		reasons = append(reasons, "review_history_available")
	}
	if rating.AverageRating < 3 {
		reasons = append(reasons, "low_customer_rating")
	}
	return score, reasons
}

func calculateConsistencyScore(pledges []domain.Pledge, checks []domain.BuyerCheck) (float64, []string) {
	if len(pledges) == 0 && len(checks) == 0 {
		return 50, []string{"no_consistency_signals"}
	}

	total := 0.0
	count := 0.0
	for _, check := range checks {
		if check.Status == "rejected" {
			continue
		}
		score := 85.0
		if !check.CategoryMatch {
			score -= 20
		}
		if check.ScoreDeltaAbs > warningDeltaThreshold {
			score -= 25
		} else if check.ScoreDeltaAbs > trustedDeltaThreshold {
			score -= 10
		}
		if check.Verdict == "high_risk" {
			score -= 25
		}
		if check.Status == "flagged" {
			score -= 10
		}
		total += clamp(score, 0, 100)
		count++
	}
	if count == 0 {
		return 70, []string{"limited_consistency_data"}
	}
	reasons := []string{}
	avg := total / count
	if avg >= 80 {
		reasons = append(reasons, "pledges_consistent_with_buyer_checks")
	}
	if avg < 55 {
		reasons = append(reasons, "buyer_checks_show_consistency_issues")
	}
	return avg, reasons
}

func calculateRecencyScore(pledges []domain.Pledge, reviews []domain.ShopReview, checks []domain.BuyerCheck) (float64, []string) {
	latest := latestActivityTime(pledges, reviews, checks)
	if latest.IsZero() {
		return 50, []string{"no_recent_activity"}
	}
	age := time.Since(latest)
	score := 45.0
	switch {
	case age <= 72*time.Hour:
		score = 100
	case age <= 7*24*time.Hour:
		score = 90
	case age <= 14*24*time.Hour:
		score = 78
	case age <= 30*24*time.Hour:
		score = 64
	}
	reasons := []string{}
	if score >= 90 {
		reasons = append(reasons, "recent_activity_available")
	}
	if score <= 50 {
		reasons = append(reasons, "trust_signals_are_stale")
	}
	return score, reasons
}

func calculateCoverageScore(pledges []domain.Pledge, reviews []domain.ShopReview, checks []domain.BuyerCheck) (float64, []string) {
	coverage := 0.0
	reasons := []string{}
	if len(pledges) > 0 {
		coverage += 40
	}
	if len(reviews) > 0 {
		coverage += 30
	}
	if len(checks) > 0 {
		coverage += 30
	}
	if coverage == 100 {
		reasons = append(reasons, "full_trust_signal_coverage")
	} else if coverage < 70 {
		reasons = append(reasons, "limited_signal_coverage")
	}
	return coverage, reasons
}

func pledgeActivityTime(pledge domain.Pledge) time.Time {
	if !pledge.CommittedAt.IsZero() {
		return pledge.CommittedAt
	}
	if !pledge.CreatedAt.IsZero() {
		return pledge.CreatedAt
	}
	return pledge.UpdatedAt
}

func latestActivityTime(pledges []domain.Pledge, reviews []domain.ShopReview, checks []domain.BuyerCheck) time.Time {
	var latest time.Time
	for _, pledge := range pledges {
		ts := pledgeActivityTime(pledge)
		if ts.After(latest) {
			latest = ts
		}
	}
	for _, review := range reviews {
		if review.UpdatedAt.After(latest) {
			latest = review.UpdatedAt
		}
	}
	for _, check := range checks {
		if check.UpdatedAt.After(latest) {
			latest = check.UpdatedAt
		}
	}
	return latest
}

func recencyWeight(updatedAt time.Time) float64 {
	age := time.Since(updatedAt)
	switch {
	case age <= 72*time.Hour:
		return 1.15
	case age <= 7*24*time.Hour:
		return 1.0
	case age <= 30*24*time.Hour:
		return 0.85
	default:
		return 0.7
	}
}

func calculateBuyerCheckTrustScore(checks []domain.BuyerCheck) (float64, int, int, []string) {
	if len(checks) == 0 {
		return 50, 0, 0, []string{"no_buyer_checks"}
	}

	total := 0.0
	totalWeight := 0.0
	trusted := 0
	highRisk := 0
	duplicateDiscounts := 0
	seenActors := map[string]int{}
	for _, check := range checks {
		if check.Status == "rejected" {
			continue
		}
		checkScore := 70.0
		switch check.Verdict {
		case "trusted":
			checkScore = 100
			trusted++
		case "warning":
			checkScore = 60
		case "high_risk":
			checkScore = 20
			highRisk++
		case "no_pledge":
			checkScore = 50
		}
		if !check.CategoryMatch {
			checkScore -= 15
		}
		if check.ScoreDeltaAbs > warningDeltaThreshold {
			checkScore -= 15
		}
		weight := 1.0
		actorKey := strings.TrimSpace(check.BuyerUserID)
		if actorKey != "" {
			seenActors[actorKey]++
			if seenActors[actorKey] > 1 {
				weight = 0.35
				duplicateDiscounts++
			}
		}
		if check.Status == "flagged" {
			weight *= 0.25
		}
		total += clamp(checkScore, 0, 100) * weight
		totalWeight += weight
	}

	reasons := make([]string, 0, 2)
	if trusted > 0 {
		reasons = append(reasons, "buyer_checks_confirmed")
	}
	if highRisk > 0 {
		reasons = append(reasons, "buyer_checks_high_risk")
	}
	if duplicateDiscounts > 0 {
		reasons = append(reasons, "duplicate_buyer_checks_discounted")
	}
	if totalWeight == 0 {
		return 50, trusted, highRisk, append(reasons, "no_eligible_buyer_checks")
	}
	return total / totalWeight, trusted, highRisk, reasons
}

const warningMaxScoreDelta = 2.5

// Mirrors buyer.BuyerCheckStatusPendingReview. Copied rather than imported:
// the buyer service already reads shop data, and one shared string is cheaper
// than the cycle that importing it back would create.
const buyerCheckStatusPendingReview = "pending_review"

func trustGrade(score float64) string {
	switch {
	case score >= 85:
		return "excellent"
	case score >= 70:
		return "good"
	case score >= 55:
		return "watch"
	default:
		return "risk"
	}
}

func clamp(value, minValue, maxValue float64) float64 {
	return math.Max(minValue, math.Min(maxValue, value))
}

func round(value float64, precision int) float64 {
	pow := math.Pow(10, float64(precision))
	return math.Round(value*pow) / pow
}

func uniqueStrings(values []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func (s *Service) ensureAdmin(ctx context.Context, userID string) error {
	user, err := s.users.GetByID(ctx, strings.TrimSpace(userID))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAdminRequired, err)
	}
	if !strings.EqualFold(strings.TrimSpace(user.Role), "admin") {
		return ErrAdminRequired
	}
	return nil
}

func normalizePagination(page, pageSize int) (int, int) {
	if page < 1 {
		page = defaultPage
	}
	if pageSize < 1 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	return page, pageSize
}

// matchesQuery folds both sides, so a name typed without tone marks finds the
// shop that has them -- which is how Vietnamese is typed on a phone.
func matchesQuery(shop domain.Shop, query string) bool {
	return textsearch.Contains(shop.Name, query) ||
		textsearch.Contains(shop.Address, query) ||
		textsearch.Contains(shop.Description, query)
}

func isAllowedModerationStatus(status string) bool {
	switch status {
	case ShopStatusActive, ShopStatusPendingReview, ShopStatusSuspended, ShopStatusRejected:
		return true
	default:
		return false
	}
}

func vietnameseShopStatus(status string) string {
	switch strings.TrimSpace(status) {
	case ShopStatusActive:
		return "đã được kích hoạt hoạt động"
	case ShopStatusPendingReview:
		return "đang chờ duyệt lại"
	case ShopStatusSuspended:
		return "đã bị tạm ngưng"
	case ShopStatusRejected:
		return "không được duyệt"
	case ShopStatusDeleted:
		return "đã đóng cửa"
	default:
		return "đã được cập nhật trạng thái"
	}
}

func validate(ownerUserID, name, address string, latitude, longitude float64) error {
	if strings.TrimSpace(ownerUserID) == "" {
		return fmt.Errorf("%w: ownerUserId is required", ErrInvalidShop)
	}
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidShop)
	}
	if strings.TrimSpace(address) == "" {
		return fmt.Errorf("%w: address is required", ErrInvalidShop)
	}
	if math.IsNaN(latitude) || latitude < -90 || latitude > 90 {
		return fmt.Errorf("%w: latitude must be between -90 and 90", ErrInvalidShop)
	}
	if math.IsNaN(longitude) || longitude < -180 || longitude > 180 {
		return fmt.Errorf("%w: longitude must be between -180 and 180", ErrInvalidShop)
	}
	return nil
}

// RoleSeller is the role an admin grants before an account may open a shop.
const RoleSeller = "seller"

// Who may open a shop: an approved seller, or an admin acting for one.
func canOpenShop(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "seller", "admin":
		return true
	default:
		return false
	}
}

// A change to a signed record has to say why.
//
// The chain proved what changed and who changed it, but never why - so a buyer
// reading "Giá: 184.000 đ → 193.000 đ" saw a number they could verify and an
// intent they had to guess. Admin moderation always carried a note; the
// seller's own edits did not.
const (
	minChangeReason = 5
	maxChangeReason = 200
)

func validateChangeReason(reason string) (string, error) {
	trimmed := strings.TrimSpace(reason)
	if len([]rune(trimmed)) < minChangeReason {
		return "", fmt.Errorf("%w: changeReason is required", ErrInvalidShop)
	}
	if len([]rune(trimmed)) > maxChangeReason {
		return "", fmt.Errorf("%w: changeReason is too long", ErrInvalidShop)
	}
	return trimmed, nil
}
