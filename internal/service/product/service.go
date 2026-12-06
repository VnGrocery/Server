package product

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	"vngrocery/internal/service/audit"
	visionservice "vngrocery/internal/service/vision"
	notificationsvc "vngrocery/internal/service/notification"
	shopsvc "vngrocery/internal/service/shop"
	"vngrocery/internal/textsearch"
)

var (
	ErrInvalidProduct  = errors.New("invalid product request")
	ErrForbidden       = errors.New("forbidden")
	ErrNotFound        = errors.New("product not found")
	ErrVersionConflict = errors.New("version conflict")
)

const (
	ProductStatusActive           = "active"
	ProductStatusDraft            = "draft"
	ProductStatusPublished        = "published"
	ProductStatusArchived         = "archived"
	ProductStatusDeleted          = "deleted"
	// FreshnessReviewSelfReported is the legacy value, kept for rows written
	// before the review queue existed. Nothing sets it any more: a new report
	// starts at domain.FreshnessReviewPending and the queue decides from there.
	// Readers must treat it as unverified, the same as pending.
	FreshnessReviewSelfReported = "self_reported"

	FreshnessReportStatusActive   = "active"
	FreshnessReportStatusFlagged  = "flagged"
	FreshnessReportStatusRejected = "rejected"
)

type CreateInput struct {
	ShopID         string
	OwnerUserID    string
	Name           string
	Description    string
	Category       string
	Tags           []string
	ImageURLs      []string
	Specs          []domain.SpecItem
	DescBlocks     []domain.DescBlock
	Certifications []CertificationInput
	Videos         []MediaInput
	Audios         []MediaInput
	FreshnessNote  string
	FreshnessScore float64
	Price          float64
	Unit           string
	Currency       string
	Status         string
}

type UpdateInput struct {
	// Why the owner is making this change. Required: it is signed with the
	// rest of the event, so the price history reads as a record of decisions
	// rather than a list of numbers.
	ChangeReason string

	ProductID       string
	ShopID          string
	OwnerUserID     string
	ExpectedVersion int
	Name            string
	Description     string
	Category        string
	Tags            []string
	ImageURLs       []string
	Specs           []domain.SpecItem
	DescBlocks      []domain.DescBlock
	Certifications  []CertificationInput
	Videos          []MediaInput
	Audios          []MediaInput
	FreshnessNote   string
	FreshnessScore  float64
	Price           float64
	Unit            string
	Currency        string
	Status          string
}

type DeleteInput struct {
	ChangeReason string

	ProductID       string
	ShopID          string
	OwnerUserID     string
	ExpectedVersion int
}

type ModerateInput struct {
	ProductID       string
	ModeratorUserID string
	ExpectedVersion int
	Status          string
	ModerationNote  string
}

type BulkUpsertInput struct {
	ShopID      string
	OwnerUserID string
	Items       []BulkUpsertItemInput
}

type BulkUpsertItemInput struct {
	ChangeReason    string
	ProductID       string
	ExpectedVersion int
	Name            string
	Description     string
	Category        string
	Tags            []string
	ImageURLs       []string
	Specs           []domain.SpecItem
	DescBlocks      []domain.DescBlock
	Certifications  []CertificationInput
	Videos          []MediaInput
	Audios          []MediaInput
	FreshnessNote   string
	FreshnessScore  float64
	Price           float64
	Unit            string
	Currency        string
	Status          string
}

type ListInput struct {
	ShopID             string
	OwnerUserID        string
	Query              string
	Category           string
	Tag                string
	Sort               string
	IncludeAllStatuses bool
}

type FreshnessReportInput struct {
	ProductID      string
	ShopID         string
	ReporterUserID string
	Score          float64
	Category       string
	Confidence     float64
	Comment        string
	ImageHash      string
	ImageCID       string

	// ScoreSource is how the reporter arrived at Score: by hand, or from a model
	// on their own device. Recorded rather than trusted - the server re-scores
	// either way - so a reader can see which claims were machine-assisted.
	ScoreSource string
}

type ModerateFreshnessReportInput struct {
	ReportID        string
	ModeratorUserID string
	ExpectedVersion int
	Status          string
	ModerationNote  string
}

type ListFreshnessReportAdminInput struct {
	ActorUserID    string
	ReportID       string
	ShopID         string
	ProductID      string
	ReporterUserID string
	Status         string
	CreatedAfter   time.Time
	CreatedBefore  time.Time
	Page           int
	PageSize       int
}

type ListFreshnessReportAdminResult struct {
	Items    []domain.ProductFreshnessReport
	Page     int
	PageSize int
	Total    int
}

type AuditLogger interface {
	Log(ctx context.Context, input audit.Input) error
}

type Service struct {
	products repository.ProductRepository
	reports  repository.ProductFreshnessReportRepository
	shops    repository.ShopRepository
	users    repository.UserRepository
	audit    AuditLogger
	events   repository.EventLogRepository
	verifier ChainVerifier

	// Set through SetSettings; nil falls back to the default limits.
	settings SettingsReader

	// Set through SetNotifier; nil means the server runs without notifications.
	notifier notificationsvc.Notifier

	// Set through SetFreshnessReviewDeps. All three nil means the review queue
	// is off and reports stay pending rather than being marked verified.
	images   ImageFetcher
	scorer   visionservice.ImageScorer
	anchorer FreshnessAnchorer

	now func() time.Time
}

func NewService(products repository.ProductRepository, reports repository.ProductFreshnessReportRepository, shops repository.ShopRepository, users repository.UserRepository, auditLogger AuditLogger) *Service {
	return &Service{
		products: products,
		reports:  reports,
		shops:    shops,
		users:    users,
		audit:    auditLogger,
		now:      time.Now,
	}
}

// ChainVerifier re-checks the hashes, signatures and links of a resource's
// recorded history.
type ChainVerifier interface {
	VerifyResource(ctx context.Context, input audit.VerifyResourceInput) (audit.VerifyResourceResult, error)
}

// WithEventLog supplies the log History reads a product's change history from,
// and the verifier that re-checks it.
//
// Set separately rather than through the constructor because only History needs
// it, and it fails loudly when absent rather than quietly returning nothing.
func (s *Service) WithEventLog(events repository.EventLogRepository, verifier ChainVerifier) *Service {
	s.events = events
	s.verifier = verifier
	return s
}

func (s *Service) Create(ctx context.Context, input CreateInput) (domain.Product, error) {
	if err := validate(input.ShopID, input.OwnerUserID, input.Name, input.Price, input.Currency, input.FreshnessScore); err != nil {
		return domain.Product{}, err
	}
	status, err := validateProductStatus(input.Status)
	if err != nil {
		return domain.Product{}, err
	}
	if s.products == nil || s.shops == nil {
		return domain.Product{}, fmt.Errorf("product dependencies are not configured")
	}
	shop, err := s.requireOwnedShop(ctx, input.ShopID, input.OwnerUserID)
	if err != nil {
		return domain.Product{}, err
	}

	now := s.now().UTC()
	certifications, err := normalizeCertifications(input.Certifications, nil, now)
	if err != nil {
		return domain.Product{}, err
	}
	product := domain.Product{
		ProductID:      uuid.NewString(),
		ShopID:         shop.ShopID,
		OwnerUserID:    strings.TrimSpace(input.OwnerUserID),
		Name:           strings.TrimSpace(input.Name),
		Description:    strings.TrimSpace(input.Description),
		Category:       strings.TrimSpace(input.Category),
		Tags:           normalizeStringSlice(input.Tags),
		ImageURLs:      normalizeStringSlice(input.ImageURLs),
		Specs:          normalizeSpecs(input.Specs),
		DescBlocks:     normalizeDescBlocks(input.DescBlocks),
		Certifications: certifications,
		Videos:         normalizeMedia(input.Videos),
		Audios:         normalizeMedia(input.Audios),
		FreshnessNote:  strings.TrimSpace(input.FreshnessNote),
		FreshnessScore: input.FreshnessScore,
		Price:          input.Price,
		Unit:           strings.TrimSpace(input.Unit),
		Currency:       defaultCurrency(input.Currency),
		Status:         status,
		Version:        1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.products.Save(ctx, product); err != nil {
		return domain.Product{}, err
	}
	if err := s.logMutation(ctx, product.OwnerUserID, product.ProductID, product.Version, "product.created", audit.MutationPayload{After: product}, "created", ""); err != nil {
		return domain.Product{}, err
	}
	return product, nil
}

func (s *Service) Update(ctx context.Context, input UpdateInput) (domain.Product, error) {
	reason, err := validateChangeReason(input.ChangeReason)
	if err != nil {
		return domain.Product{}, err
	}
	if strings.TrimSpace(input.ProductID) == "" {
		return domain.Product{}, fmt.Errorf("%w: productId is required", ErrInvalidProduct)
	}
	if err := validate(input.ShopID, input.OwnerUserID, input.Name, input.Price, input.Currency, input.FreshnessScore); err != nil {
		return domain.Product{}, err
	}
	if input.ExpectedVersion <= 0 {
		return domain.Product{}, ErrVersionConflict
	}
	if s.products == nil || s.shops == nil {
		return domain.Product{}, fmt.Errorf("product dependencies are not configured")
	}
	if _, err := s.requireOwnedShop(ctx, input.ShopID, input.OwnerUserID); err != nil {
		return domain.Product{}, err
	}
	existing, err := s.products.GetByID(ctx, strings.TrimSpace(input.ProductID))
	if err != nil || existing.ProductID == "" || existing.Status == ProductStatusDeleted {
		return domain.Product{}, ErrNotFound
	}
	if existing.ShopID != strings.TrimSpace(input.ShopID) || existing.OwnerUserID != strings.TrimSpace(input.OwnerUserID) {
		return domain.Product{}, ErrForbidden
	}
	if existing.Version != input.ExpectedVersion {
		return domain.Product{}, ErrVersionConflict
	}

	before := existing
	existing.Name = strings.TrimSpace(input.Name)
	existing.Description = strings.TrimSpace(input.Description)
	existing.Category = strings.TrimSpace(input.Category)
	existing.Tags = normalizeStringSlice(input.Tags)
	existing.ImageURLs = normalizeStringSlice(input.ImageURLs)
	existing.Specs = normalizeSpecs(input.Specs)
	existing.DescBlocks = normalizeDescBlocks(input.DescBlocks)
	certifications, err := normalizeCertifications(input.Certifications, before.Certifications, s.now().UTC())
	if err != nil {
		return domain.Product{}, err
	}
	existing.Certifications = certifications
	existing.Videos = normalizeMedia(input.Videos)
	existing.Audios = normalizeMedia(input.Audios)
	existing.FreshnessNote = strings.TrimSpace(input.FreshnessNote)
	existing.FreshnessScore = input.FreshnessScore
	existing.Price = input.Price
	if strings.TrimSpace(input.Unit) != "" || before.Unit == "" {
		existing.Unit = strings.TrimSpace(input.Unit)
	}
	existing.Currency = defaultCurrency(input.Currency)
	if strings.TrimSpace(input.Status) != "" {
		status, err := validateProductStatus(input.Status)
		if err != nil {
			return domain.Product{}, err
		}
		existing.Status = status
	}
	existing.Version++
	existing.UpdatedAt = s.now().UTC()
	if err := s.products.Save(ctx, existing); err != nil {
		return domain.Product{}, err
	}
	if err := s.logMutation(ctx, existing.OwnerUserID, existing.ProductID, existing.Version, "product.updated", audit.MutationPayload{
		Before: before,
		After:  existing,
	}, "updated", reason); err != nil {
		return domain.Product{}, err
	}
	return existing, nil
}

func (s *Service) Delete(ctx context.Context, input DeleteInput) (domain.Product, error) {
	reason, err := validateChangeReason(input.ChangeReason)
	if err != nil {
		return domain.Product{}, err
	}
	if strings.TrimSpace(input.ProductID) == "" {
		return domain.Product{}, fmt.Errorf("%w: productId is required", ErrInvalidProduct)
	}
	if strings.TrimSpace(input.ShopID) == "" {
		return domain.Product{}, fmt.Errorf("%w: shopId is required", ErrInvalidProduct)
	}
	if strings.TrimSpace(input.OwnerUserID) == "" {
		return domain.Product{}, fmt.Errorf("%w: ownerUserId is required", ErrInvalidProduct)
	}
	if input.ExpectedVersion <= 0 {
		return domain.Product{}, ErrVersionConflict
	}
	if s.products == nil || s.shops == nil {
		return domain.Product{}, fmt.Errorf("product dependencies are not configured")
	}
	if _, err := s.requireOwnedShop(ctx, input.ShopID, input.OwnerUserID); err != nil {
		return domain.Product{}, err
	}
	existing, err := s.products.GetByID(ctx, strings.TrimSpace(input.ProductID))
	if err != nil || existing.ProductID == "" || existing.Status == ProductStatusDeleted {
		return domain.Product{}, ErrNotFound
	}
	if existing.ShopID != strings.TrimSpace(input.ShopID) || existing.OwnerUserID != strings.TrimSpace(input.OwnerUserID) {
		return domain.Product{}, ErrForbidden
	}
	if existing.Version != input.ExpectedVersion {
		return domain.Product{}, ErrVersionConflict
	}

	before := existing
	existing.Status = ProductStatusDeleted
	existing.Version++
	existing.UpdatedAt = s.now().UTC()
	if err := s.products.Save(ctx, existing); err != nil {
		return domain.Product{}, err
	}
	if err := s.logMutation(ctx, existing.OwnerUserID, existing.ProductID, existing.Version, "product.deleted", audit.MutationPayload{
		Before: before,
		After:  existing,
	}, "deleted", reason); err != nil {
		return domain.Product{}, err
	}
	return existing, nil
}

func (s *Service) Moderate(ctx context.Context, input ModerateInput) (domain.Product, error) {
	if strings.TrimSpace(input.ProductID) == "" {
		return domain.Product{}, fmt.Errorf("%w: productId is required", ErrInvalidProduct)
	}
	if input.ExpectedVersion <= 0 {
		return domain.Product{}, ErrVersionConflict
	}
	status, err := validateProductStatus(input.Status)
	if err != nil {
		return domain.Product{}, err
	}
	if s.products == nil || s.users == nil {
		return domain.Product{}, fmt.Errorf("product moderation dependencies are not configured")
	}
	if err := s.ensureAdmin(ctx, input.ModeratorUserID); err != nil {
		return domain.Product{}, err
	}
	existing, err := s.products.GetByID(ctx, strings.TrimSpace(input.ProductID))
	if err != nil || existing.ProductID == "" {
		return domain.Product{}, ErrNotFound
	}
	if existing.Version != input.ExpectedVersion {
		return domain.Product{}, ErrVersionConflict
	}

	before := existing
	now := s.now().UTC()
	existing.Status = status
	existing.ModeratedByUserID = strings.TrimSpace(input.ModeratorUserID)
	existing.ModerationNote = strings.TrimSpace(input.ModerationNote)
	existing.ModeratedAt = &now
	existing.Version++
	existing.UpdatedAt = now
	if err := s.products.Save(ctx, existing); err != nil {
		return domain.Product{}, err
	}
	if err := s.logMutation(ctx, existing.ModeratedByUserID, existing.ProductID, existing.Version, "product.moderated", audit.MutationPayload{Before: before, After: existing}, "moderated", existing.ModerationNote); err != nil {
		return domain.Product{}, err
	}
	notificationsvc.Notify(ctx, s.notifier, notificationsvc.CreateInput{
		UserID:       existing.OwnerUserID,
		Kind:         domain.NotificationProductModerated,
		Title:        fmt.Sprintf("Sản phẩm %q: %s", existing.Name, vietnameseProductStatus(existing.Status)),
		Body:         existing.ModerationNote,
		ResourceType: "product",
		ResourceID:   existing.ProductID,
	})
	return existing, nil
}

func (s *Service) BulkUpsert(ctx context.Context, input BulkUpsertInput) ([]domain.Product, error) {
	if strings.TrimSpace(input.ShopID) == "" || strings.TrimSpace(input.OwnerUserID) == "" {
		return nil, fmt.Errorf("%w: shopId and ownerUserId are required", ErrInvalidProduct)
	}
	if len(input.Items) == 0 {
		return nil, fmt.Errorf("%w: items are required", ErrInvalidProduct)
	}
	results := make([]domain.Product, 0, len(input.Items))
	for _, item := range input.Items {
		if strings.TrimSpace(item.ProductID) == "" {
			product, err := s.Create(ctx, CreateInput{
				ShopID:         input.ShopID,
				OwnerUserID:    input.OwnerUserID,
				Name:           item.Name,
				Description:    item.Description,
				Category:       item.Category,
				Tags:           item.Tags,
				ImageURLs:      item.ImageURLs,
				Specs:          item.Specs,
				DescBlocks:     item.DescBlocks,
				Certifications: item.Certifications,
				Videos:         item.Videos,
				Audios:         item.Audios,
				FreshnessNote:  item.FreshnessNote,
				FreshnessScore: item.FreshnessScore,
				Price:          item.Price,
				Unit:           item.Unit,
				Currency:       item.Currency,
				Status:         item.Status,
			})
			if err != nil {
				return nil, err
			}
			results = append(results, product)
			continue
		}
		reason := strings.TrimSpace(item.ChangeReason)
		if reason == "" {
			reason = "Cập nhật hàng loạt"
		}
		product, err := s.Update(ctx, UpdateInput{
			ChangeReason:    reason,
			ProductID:       item.ProductID,
			ShopID:          input.ShopID,
			OwnerUserID:     input.OwnerUserID,
			ExpectedVersion: item.ExpectedVersion,
			Name:            item.Name,
			Description:     item.Description,
			Category:        item.Category,
			Tags:            item.Tags,
			ImageURLs:       item.ImageURLs,
			Specs:           item.Specs,
			DescBlocks:      item.DescBlocks,
			Certifications:  item.Certifications,
			Videos:          item.Videos,
			Audios:          item.Audios,
			FreshnessNote:   item.FreshnessNote,
			FreshnessScore:  item.FreshnessScore,
			Price:           item.Price,
			Unit:            item.Unit,
			Currency:        item.Currency,
			Status:          item.Status,
		})
		if err != nil {
			return nil, err
		}
		results = append(results, product)
	}
	return results, nil
}

func (s *Service) GetByID(ctx context.Context, shopID, productID string) (domain.Product, error) {
	if strings.TrimSpace(shopID) == "" || strings.TrimSpace(productID) == "" {
		return domain.Product{}, fmt.Errorf("%w: shopId and productId are required", ErrInvalidProduct)
	}
	if s.products == nil || s.shops == nil {
		return domain.Product{}, fmt.Errorf("product dependencies are not configured")
	}
	shop, err := s.shops.GetByID(ctx, strings.TrimSpace(shopID))
	if err != nil || shop.ShopID == "" || shop.Status == shopsvc.ShopStatusDeleted {
		return domain.Product{}, ErrNotFound
	}
	product, err := s.products.GetByID(ctx, strings.TrimSpace(productID))
	if err != nil || product.ProductID == "" || !isPublicProductStatus(product.Status) || product.ShopID != strings.TrimSpace(shopID) {
		return domain.Product{}, ErrNotFound
	}
	return product, nil
}

func (s *Service) List(ctx context.Context, input ListInput) ([]domain.Product, error) {
	if strings.TrimSpace(input.ShopID) == "" {
		return nil, fmt.Errorf("%w: shopId is required", ErrInvalidProduct)
	}
	if s.products == nil || s.shops == nil {
		return nil, fmt.Errorf("product dependencies are not configured")
	}
	shop, err := s.shops.GetByID(ctx, strings.TrimSpace(input.ShopID))
	if err != nil || shop.ShopID == "" || (!input.IncludeAllStatuses && shop.Status == shopsvc.ShopStatusDeleted) {
		return nil, ErrNotFound
	}
	products, err := s.products.List(ctx, repository.ProductListFilter{
		ShopID:      strings.TrimSpace(input.ShopID),
		Status:      "",
		OwnerUserID: strings.TrimSpace(input.OwnerUserID),
	})
	if err != nil {
		return nil, err
	}
	if !input.IncludeAllStatuses {
		public := products[:0]
		for _, product := range products {
			if isPublicProductStatus(product.Status) {
				public = append(public, product)
			}
		}
		products = public
	}
	products = filterProducts(products, input)
	sortProducts(products, input.Sort)
	return products, nil
}

func (s *Service) ensureAdmin(ctx context.Context, userID string) error {
	if strings.TrimSpace(userID) == "" {
		return ErrForbidden
	}
	user, err := s.users.GetByID(ctx, strings.TrimSpace(userID))
	if err != nil {
		return ErrForbidden
	}
	if !strings.EqualFold(strings.TrimSpace(user.Role), "admin") {
		return ErrForbidden
	}
	return nil
}

func (s *Service) CreateFreshnessReport(ctx context.Context, input FreshnessReportInput) (domain.ProductFreshnessReport, error) {
	if err := validateFreshnessReportInput(input); err != nil {
		return domain.ProductFreshnessReport{}, err
	}
	if s.products == nil || s.shops == nil || s.reports == nil {
		return domain.ProductFreshnessReport{}, fmt.Errorf("product freshness report dependencies are not configured")
	}
	if err := s.ensureFreshnessReportQuota(ctx, input.ReporterUserID); err != nil {
		return domain.ProductFreshnessReport{}, err
	}
	product, err := s.GetByID(ctx, input.ShopID, input.ProductID)
	if err != nil {
		return domain.ProductFreshnessReport{}, err
	}

	now := s.now().UTC()
	scoreSource := normalizeScoreSource(input.ScoreSource)
	report := domain.ProductFreshnessReport{
		ReportID:       uuid.NewString(),
		ProductID:      product.ProductID,
		ShopID:         product.ShopID,
		ReporterUserID: strings.TrimSpace(input.ReporterUserID),
		Status:         FreshnessReportStatusActive,
		ReviewStatus:   domain.FreshnessReviewPending,
		ScoreSource:    scoreSource,
		Version:        1,
		Score:          input.Score,
		Category:       strings.TrimSpace(input.Category),
		Confidence:     input.Confidence,
		Comment:        strings.TrimSpace(input.Comment),
		ImageHash:      strings.TrimSpace(input.ImageHash),
		ImageCID:       strings.TrimSpace(input.ImageCID),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	// When no server-side AI scorer is configured, freshness AI runs on the
	// mobile device (ONNX). Device-scored reports with confidence > 0 are
	// accepted as verified immediately and queued for Besu anchoring; manual
	// slider reports stay pending for admin moderation.
	if s.scorer == nil && scoreSource == domain.FreshnessScoreSourceDevice && input.Confidence > 0 {
		report.ReviewStatus = domain.FreshnessReviewVerified
		report.AIScore = input.Score
		report.AICategory = strings.TrimSpace(input.Category)
		report.AIConfidence = input.Confidence
		report.ReviewedAt = &now
		report.ReviewNote = "Đã chấm độ tươi bằng ONNX trên thiết bị."
		if s.anchorer != nil {
			prepared, err := s.anchorer.PrepareFreshnessReport(report)
			if err != nil {
				return domain.ProductFreshnessReport{}, err
			}
			report = prepared
		}
	}
	if err := s.reports.Save(ctx, report); err != nil {
		return domain.ProductFreshnessReport{}, err
	}
	if report.ReviewStatus == domain.FreshnessReviewVerified && s.products != nil {
		product.FreshnessScore = report.Score
		product.UpdatedAt = now
		_ = s.products.Save(ctx, product)
	}
	if err := s.logReportMutation(ctx, report.ReporterUserID, report.ReportID, report.Version, "product_freshness_report.created", audit.MutationPayload{After: report}, "created"); err != nil {
		return domain.ProductFreshnessReport{}, err
	}
	return report, nil
}

func (s *Service) ModerateFreshnessReport(ctx context.Context, input ModerateFreshnessReportInput) (domain.ProductFreshnessReport, error) {
	if strings.TrimSpace(input.ReportID) == "" {
		return domain.ProductFreshnessReport{}, fmt.Errorf("%w: reportId is required", ErrInvalidProduct)
	}
	if strings.TrimSpace(input.ModeratorUserID) == "" {
		return domain.ProductFreshnessReport{}, fmt.Errorf("%w: moderatorUserId is required", ErrInvalidProduct)
	}
	if input.ExpectedVersion <= 0 {
		return domain.ProductFreshnessReport{}, ErrVersionConflict
	}
	if s.reports == nil || s.users == nil {
		return domain.ProductFreshnessReport{}, fmt.Errorf("product freshness report moderation dependencies are not configured")
	}
	if err := s.ensureAdmin(ctx, input.ModeratorUserID); err != nil {
		return domain.ProductFreshnessReport{}, err
	}

	report, err := s.reports.GetByID(ctx, strings.TrimSpace(input.ReportID))
	if err != nil || report.ReportID == "" {
		return domain.ProductFreshnessReport{}, ErrNotFound
	}
	if report.Version != input.ExpectedVersion {
		return domain.ProductFreshnessReport{}, ErrVersionConflict
	}
	status, err := validateFreshnessReportStatus(input.Status)
	if err != nil {
		return domain.ProductFreshnessReport{}, err
	}

	before := report
	report.Status = status
	report.Version++
	report.ModeratedByUserID = strings.TrimSpace(input.ModeratorUserID)
	report.ModerationNote = strings.TrimSpace(input.ModerationNote)
	now := s.now().UTC()
	report.ModeratedAt = &now
	report.UpdatedAt = now
	if status == FreshnessReportStatusActive && report.ReviewStatus != domain.FreshnessReviewVerified {
		report.ReviewStatus = domain.FreshnessReviewVerified
		report.ReviewedAt = &now
		if strings.TrimSpace(report.ReviewNote) == "" {
			report.ReviewNote = "Đã được quản trị viên duyệt hợp lệ."
		}
		if s.anchorer != nil && strings.TrimSpace(report.ChainAnchorStatus) == "" {
			prepared, err := s.anchorer.PrepareFreshnessReport(report)
			if err != nil {
				return domain.ProductFreshnessReport{}, err
			}
			report = prepared
		}
	}
	if err := s.reports.Save(ctx, report); err != nil {
		return domain.ProductFreshnessReport{}, err
	}
	if status == FreshnessReportStatusActive && s.products != nil && strings.TrimSpace(report.ProductID) != "" {
		if prod, err := s.products.GetByID(ctx, report.ProductID); err == nil && prod.ProductID != "" && prod.Status != ProductStatusDeleted {
			prod.FreshnessScore = report.Score
			prod.UpdatedAt = now
			_ = s.products.Save(ctx, prod)
		}
	}
	if err := s.logReportMutation(ctx, input.ModeratorUserID, report.ReportID, report.Version, "product_freshness_report.moderated", audit.MutationPayload{
		Before: before,
		After:  report,
	}, report.Status); err != nil {
		return domain.ProductFreshnessReport{}, err
	}
	notificationsvc.Notify(ctx, s.notifier, notificationsvc.CreateInput{
		UserID:       report.ReporterUserID,
		Kind:         domain.NotificationFreshnessReviewed,
		Title:        fmt.Sprintf("Đánh giá độ tươi của bạn: %s", vietnameseFreshnessStatus(report.Status)),
		Body:         report.ModerationNote,
		ResourceType: "product_freshness_report",
		ResourceID:   report.ReportID,
	})
	return report, nil
}

func (s *Service) ListFreshnessReports(ctx context.Context, shopID, productID string) ([]domain.ProductFreshnessReport, error) {
	if strings.TrimSpace(shopID) == "" || strings.TrimSpace(productID) == "" {
		return nil, fmt.Errorf("%w: shopId and productId are required", ErrInvalidProduct)
	}
	if s.products == nil || s.shops == nil || s.reports == nil {
		return nil, fmt.Errorf("product freshness report dependencies are not configured")
	}
	if _, err := s.GetByID(ctx, shopID, productID); err != nil {
		return nil, err
	}
	reports, err := s.reports.ListByProductID(ctx, strings.TrimSpace(productID))
	if err != nil {
		return nil, err
	}
	active := make([]domain.ProductFreshnessReport, 0, len(reports))
	for _, report := range reports {
		if report.ShopID != strings.TrimSpace(shopID) || report.Status != FreshnessReportStatusActive {
			continue
		}
		// Only surface reports confirmed by review (or legacy rows without a reviewStatus);
		// pending, disputed, and failed rows belong in the admin queue only.
		if report.ReviewStatus != "" && report.ReviewStatus != domain.FreshnessReviewVerified {
			continue
		}
		active = append(active, report)
	}
	return active, nil
}

func (s *Service) ListFreshnessReportsAdmin(ctx context.Context, input ListFreshnessReportAdminInput) (ListFreshnessReportAdminResult, error) {
	if strings.TrimSpace(input.ActorUserID) == "" {
		return ListFreshnessReportAdminResult{}, fmt.Errorf("%w: actorUserId is required", ErrInvalidProduct)
	}
	if s.reports == nil || s.users == nil {
		return ListFreshnessReportAdminResult{}, fmt.Errorf("product freshness report list dependencies are not configured")
	}
	if err := s.ensureAdmin(ctx, input.ActorUserID); err != nil {
		return ListFreshnessReportAdminResult{}, err
	}

	page := input.Page
	if page <= 0 {
		page = 1
	}
	pageSize := input.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}

	items, err := s.reports.List(ctx, repository.ProductFreshnessReportListFilter{
		ReportID:       strings.TrimSpace(input.ReportID),
		ShopID:         strings.TrimSpace(input.ShopID),
		ProductID:      strings.TrimSpace(input.ProductID),
		ReporterUserID: strings.TrimSpace(input.ReporterUserID),
		Status:         strings.TrimSpace(input.Status),
		CreatedAfter:   input.CreatedAfter,
		CreatedBefore:  input.CreatedBefore,
	})
	if err != nil {
		return ListFreshnessReportAdminResult{}, err
	}

	total := len(items)
	start := (page - 1) * pageSize
	if start >= total {
		return ListFreshnessReportAdminResult{Items: []domain.ProductFreshnessReport{}, Page: page, PageSize: pageSize, Total: total}, nil
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	return ListFreshnessReportAdminResult{
		Items:    items[start:end],
		Page:     page,
		PageSize: pageSize,
		Total:    total,
	}, nil
}

func (s *Service) requireOwnedShop(ctx context.Context, shopID, ownerUserID string) (domain.Shop, error) {
	shop, err := s.shops.GetByID(ctx, strings.TrimSpace(shopID))
	if err != nil || shop.ShopID == "" || shop.Status == shopsvc.ShopStatusDeleted {
		return domain.Shop{}, ErrNotFound
	}
	if shop.OwnerUserID != strings.TrimSpace(ownerUserID) {
		return domain.Shop{}, ErrForbidden
	}
	if strings.TrimSpace(shop.Status) != "" && !strings.EqualFold(strings.TrimSpace(shop.Status), shopsvc.ShopStatusActive) {
		return domain.Shop{}, ErrForbidden
	}
	return shop, nil
}

func (s *Service) logMutation(ctx context.Context, actorUserID, productID string, version int, action string, payload any, status, reason string) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Log(ctx, audit.Input{
		ActorUserID:     strings.TrimSpace(actorUserID),
		ResourceType:    "product",
		ResourceID:      strings.TrimSpace(productID),
		ResourceVersion: version,
		Action:          action,
		Status:          status,
		Reason:          strings.TrimSpace(reason),
		Payload:         payload,
	})
}

func (s *Service) logReportMutation(ctx context.Context, actorUserID, reportID string, version int, action string, payload any, status string) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Log(ctx, audit.Input{
		ActorUserID:     strings.TrimSpace(actorUserID),
		ResourceType:    "product_freshness_report",
		ResourceID:      strings.TrimSpace(reportID),
		ResourceVersion: version,
		Action:          action,
		Status:          status,
		Payload:         payload,
	})
}

func validate(shopID, ownerUserID, name string, price float64, currency string, freshnessScore float64) error {
	if strings.TrimSpace(shopID) == "" {
		return fmt.Errorf("%w: shopId is required", ErrInvalidProduct)
	}
	if strings.TrimSpace(ownerUserID) == "" {
		return fmt.Errorf("%w: ownerUserId is required", ErrInvalidProduct)
	}
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidProduct)
	}
	if price < 0 {
		return fmt.Errorf("%w: price must be greater than or equal to 0", ErrInvalidProduct)
	}
	if price > 0 && normalizeCurrency(currency) == "" {
		return fmt.Errorf("%w: currency is required when price is set", ErrInvalidProduct)
	}
	if freshnessScore < 0 || freshnessScore > 10 {
		return fmt.Errorf("%w: freshnessScore must be between 0 and 10", ErrInvalidProduct)
	}
	return nil
}

func validateProductStatus(status string) (string, error) {
	normalized := normalizeProductStatus(status)
	switch normalized {
	case ProductStatusActive, ProductStatusDraft, ProductStatusPublished, ProductStatusArchived, ProductStatusDeleted:
		return normalized, nil
	default:
		return "", fmt.Errorf("%w: invalid status", ErrInvalidProduct)
	}
}

func normalizeProductStatus(status string) string {
	normalized := strings.ToLower(strings.TrimSpace(status))
	if normalized == "" {
		return ProductStatusActive
	}
	return normalized
}

func isPublicProductStatus(status string) bool {
	return status == ProductStatusActive || status == ProductStatusPublished
}

func validateFreshnessReportInput(input FreshnessReportInput) error {
	if strings.TrimSpace(input.ShopID) == "" {
		return fmt.Errorf("%w: shopId is required", ErrInvalidProduct)
	}
	if strings.TrimSpace(input.ProductID) == "" {
		return fmt.Errorf("%w: productId is required", ErrInvalidProduct)
	}
	if strings.TrimSpace(input.ReporterUserID) == "" {
		return fmt.Errorf("%w: reporterUserId is required", ErrInvalidProduct)
	}
	if strings.TrimSpace(input.Category) == "" {
		return fmt.Errorf("%w: category is required", ErrInvalidProduct)
	}
	if strings.TrimSpace(input.ImageHash) == "" {
		return fmt.Errorf("%w: imageHash is required", ErrInvalidProduct)
	}
	if input.Score < 0 || input.Score > 10 {
		return fmt.Errorf("%w: score must be between 0 and 10", ErrInvalidProduct)
	}
	if input.Confidence < 0 || input.Confidence > 1 {
		return fmt.Errorf("%w: confidence must be between 0 and 1", ErrInvalidProduct)
	}
	return nil
}

func validateFreshnessReportStatus(status string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(status))
	switch normalized {
	case FreshnessReportStatusActive, FreshnessReportStatusFlagged, FreshnessReportStatusRejected:
		return normalized, nil
	default:
		return "", fmt.Errorf("%w: invalid freshness report status", ErrInvalidProduct)
	}
}

// SettingsReader is the slice of the settings service the quota check needs.
type SettingsReader interface {
	Get(ctx context.Context) (domain.RuntimeSettings, error)
}

func (s *Service) SetSettings(reader SettingsReader) { s.settings = reader }

func (s *Service) SetNotifier(notifier notificationsvc.Notifier) { s.notifier = notifier }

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

func (s *Service) ensureFreshnessReportQuota(ctx context.Context, reporterUserID string) error {
	limits := s.runtimeSettings(ctx)
	window := limits.RateLimitWindow()
	now := s.now().UTC()

	// Filtered in the query rather than listing every report the user has ever
	// filed: sending one photo should not cost more because they have sent
	// many before.
	reports, err := s.reports.List(ctx, repository.ProductFreshnessReportListFilter{
		ReporterUserID: strings.TrimSpace(reporterUserID),
		CreatedAfter:   now.Add(-window),
	})
	if err != nil {
		return err
	}
	if len(reports) >= limits.FreshnessReportPerHour {
		// A rate-limit error, not an invalid-product one: hitting the quota used
		// to answer 400 "invalid product", which told the reporter their photo
		// was wrong when the only problem was timing.
		//
		// List sorts newest first, so the last entry leaves the window first.
		oldest := reports[len(reports)-1].CreatedAt
		wait := oldest.Add(window).Sub(now)
		if wait < 0 {
			wait = 0
		}
		return domain.RateLimitedError{RetryAfter: wait}
	}
	return nil
}

// normalizeScoreSource defaults to manual: an unrecognised value would end up
// claiming a device score the report cannot support.
func normalizeScoreSource(source string) string {
	if strings.EqualFold(strings.TrimSpace(source), domain.FreshnessScoreSourceDevice) {
		return domain.FreshnessScoreSourceDevice
	}
	return domain.FreshnessScoreSourceManual
}

func normalizeCurrency(currency string) string {
	return strings.ToUpper(strings.TrimSpace(currency))
}

func defaultCurrency(currency string) string {
	normalized := normalizeCurrency(currency)
	if normalized == "" {
		return "VND"
	}
	return normalized
}

func normalizeStringSlice(values []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

// normalizeSpecs drops rows the seller left blank.
//
// The form shows empty rows by default, so submitting untouched ones is the
// normal case rather than a mistake: they are skipped, not rejected. A row
// with a value but no label is kept - losing the value silently would be
// worse than showing it unlabelled.
func normalizeSpecs(items []domain.SpecItem) []domain.SpecItem {
	result := make([]domain.SpecItem, 0, len(items))
	for _, item := range items {
		key := strings.TrimSpace(item.Key)
		value := strings.TrimSpace(item.Value)
		if key == "" && value == "" {
			continue
		}
		result = append(result, domain.SpecItem{Key: key, Value: value})
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// normalizeDescBlocks drops empty blocks and anything of an unknown type.
//
// The type is what the renderer switches on, so an unrecognised one would
// reach the buyer's screen as a blank gap.
func normalizeDescBlocks(blocks []domain.DescBlock) []domain.DescBlock {
	result := make([]domain.DescBlock, 0, len(blocks))
	for _, block := range blocks {
		normalized := domain.DescBlock{
			Type:    strings.ToLower(strings.TrimSpace(block.Type)),
			Text:    strings.TrimSpace(block.Text),
			Items:   normalizeStringSlice(block.Items),
			CID:     strings.TrimSpace(block.CID),
			Caption: strings.TrimSpace(block.Caption),
		}
		switch normalized.Type {
		case domain.DescBlockHeading, domain.DescBlockParagraph:
			if normalized.Text == "" {
				continue
			}
			normalized.Items = nil
			normalized.CID = ""
			normalized.Caption = ""
		case domain.DescBlockBullets:
			if len(normalized.Items) == 0 {
				continue
			}
			normalized.Text = ""
			normalized.CID = ""
			normalized.Caption = ""
		case domain.DescBlockImage:
			if normalized.CID == "" {
				continue
			}
			normalized.Text = ""
			normalized.Items = nil
		default:
			continue
		}
		result = append(result, normalized)
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func filterProducts(products []domain.Product, input ListInput) []domain.Product {
	query := strings.ToLower(strings.TrimSpace(input.Query))
	category := strings.ToLower(strings.TrimSpace(input.Category))
	tag := strings.ToLower(strings.TrimSpace(input.Tag))
	if query == "" && category == "" && tag == "" {
		return products
	}
	filtered := make([]domain.Product, 0, len(products))
	for _, product := range products {
		if category != "" && strings.ToLower(strings.TrimSpace(product.Category)) != category {
			continue
		}
		if tag != "" && !hasTag(product.Tags, tag) {
			continue
		}
		if query != "" && !matchesProductQuery(product, query) {
			continue
		}
		filtered = append(filtered, product)
	}
	return filtered
}

func hasTag(tags []string, expected string) bool {
	for _, tag := range tags {
		if strings.ToLower(strings.TrimSpace(tag)) == expected {
			return true
		}
	}
	return false
}

// matchesProductQuery folds both sides, so "sau rieng" finds "Sầu riêng".
func matchesProductQuery(product domain.Product, query string) bool {
	if textsearch.Contains(product.Name, query) ||
		textsearch.Contains(product.Description, query) ||
		textsearch.Contains(product.Category, query) {
		return true
	}
	for _, tag := range product.Tags {
		if textsearch.Contains(tag, query) {
			return true
		}
	}
	return false
}

func sortProducts(products []domain.Product, sortBy string) {
	switch strings.TrimSpace(sortBy) {
	case "name":
		sort.Slice(products, func(i, j int) bool { return strings.ToLower(products[i].Name) < strings.ToLower(products[j].Name) })
	case "freshnessScore":
		sort.Slice(products, func(i, j int) bool { return products[i].FreshnessScore > products[j].FreshnessScore })
	default:
		sort.Slice(products, func(i, j int) bool { return products[i].CreatedAt.Before(products[j].CreatedAt) })
	}
}

// A change to a signed record has to say why. See the same rule in the shop
// service: the chain proved what changed and who changed it, never why.
const (
	minChangeReason = 5
	maxChangeReason = 200
)

func validateChangeReason(reason string) (string, error) {
	trimmed := strings.TrimSpace(reason)
	if len([]rune(trimmed)) < minChangeReason {
		return "", fmt.Errorf("%w: changeReason is required", ErrInvalidProduct)
	}
	if len([]rune(trimmed)) > maxChangeReason {
		return "", fmt.Errorf("%w: changeReason is too long", ErrInvalidProduct)
	}
	return trimmed, nil
}

func vietnameseProductStatus(status string) string {
	switch strings.TrimSpace(status) {
	case ProductStatusPublished, ProductStatusActive:
		return "đã được duyệt hiển thị"
	case ProductStatusDraft:
		return "đã chuyển về bản nháp"
	case ProductStatusArchived:
		return "đã bị tạm ẩn"
	case ProductStatusDeleted:
		return "đã bị gỡ bỏ"
	default:
		return "đã được cập nhật trạng thái"
	}
}

func vietnameseFreshnessStatus(status string) string {
	switch strings.TrimSpace(status) {
	case FreshnessReportStatusActive:
		return "đã được xác nhận hợp lệ"
	case FreshnessReportStatusFlagged:
		return "đã bị đánh dấu cần xem lại"
	case FreshnessReportStatusRejected:
		return "không được chấp thuận"
	default:
		return "đã được xem xét"
	}
}
