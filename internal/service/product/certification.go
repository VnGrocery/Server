package product

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	"vngrocery/internal/service/audit"
	notificationsvc "vngrocery/internal/service/notification"
)

// CertificationInput is one label as the seller submitted it.
//
// There is no status field, and that is the point: a seller who could set it
// would verify their own OCOP claim. Status comes from ReviewCertification or
// from the previous stored value, never from the request.
type CertificationInput struct {
	CertID        string
	Kind          string
	Name          string
	Issuer        string
	CertificateNo string
	OCOPStars     int
	IssuedAt      *time.Time
	ExpiresAt     *time.Time
	DocumentCID   string
}

type ReviewCertificationInput struct {
	ProductID       string
	CertID          string
	ModeratorUserID string
	ExpectedVersion int
	Status          string
	ReviewNote      string
}

type MediaInput struct {
	CID         string
	ContentType string
	Title       string
	DurationSec int
	SizeBytes   int64
}

const maxOCOPStars = 5

// normalizeCertifications merges what the seller sent with what was already
// stored, carrying each label's review verdict forward.
//
// The rule that matters: an edit to any field an admin looked at - the kind,
// the issuer, the certificate number, the star count or the scanned document -
// sends the label back to pending_review. Otherwise a seller could get a
// harmless label verified and then rewrite it into a stronger claim, and the
// verified badge would survive the swap.
func normalizeCertifications(inputs []CertificationInput, existing []domain.Certification, now time.Time) ([]domain.Certification, error) {
	previous := make(map[string]domain.Certification, len(existing))
	for _, item := range existing {
		previous[item.CertID] = item
	}

	result := make([]domain.Certification, 0, len(inputs))
	seen := make(map[string]bool, len(inputs))
	for _, input := range inputs {
		kind, err := validateCertKind(input.Kind)
		if err != nil {
			return nil, err
		}
		cert := domain.Certification{
			CertID:        strings.TrimSpace(input.CertID),
			Kind:          kind,
			Name:          strings.TrimSpace(input.Name),
			Issuer:        strings.TrimSpace(input.Issuer),
			CertificateNo: strings.TrimSpace(input.CertificateNo),
			IssuedAt:      input.IssuedAt,
			ExpiresAt:     input.ExpiresAt,
			DocumentCID:   strings.TrimSpace(input.DocumentCID),
			Status:        domain.CertStatusPending,
		}
		if kind == domain.CertKindOCOP {
			if input.OCOPStars < 1 || input.OCOPStars > maxOCOPStars {
				return nil, fmt.Errorf("%w: ocopStars must be between 1 and %d", ErrInvalidProduct, maxOCOPStars)
			}
			cert.OCOPStars = input.OCOPStars
		}
		if cert.Kind == domain.CertKindOther && cert.Name == "" {
			return nil, fmt.Errorf("%w: name is required when kind is %s", ErrInvalidProduct, domain.CertKindOther)
		}
		if cert.ExpiresAt != nil && cert.IssuedAt != nil && cert.ExpiresAt.Before(*cert.IssuedAt) {
			return nil, fmt.Errorf("%w: expiresAt is before issuedAt", ErrInvalidProduct)
		}

		if cert.CertID == "" {
			cert.CertID = uuid.NewString()
		}
		if seen[cert.CertID] {
			return nil, fmt.Errorf("%w: duplicate certId %s", ErrInvalidProduct, cert.CertID)
		}
		seen[cert.CertID] = true

		if before, ok := previous[cert.CertID]; ok && !certificationReviewInvalidated(before, cert) {
			cert.Status = before.Status
			cert.ReviewNote = before.ReviewNote
			cert.ReviewedByUserID = before.ReviewedByUserID
			cert.ReviewedAt = before.ReviewedAt
		}
		result = append(result, cert)
	}
	if len(result) == 0 {
		return nil, nil
	}
	return result, nil
}

// certificationReviewInvalidated reports whether the edit changed something a
// reviewer had to read to reach their verdict.
func certificationReviewInvalidated(before, after domain.Certification) bool {
	nameChangedOnOther := (before.Kind == domain.CertKindOther || after.Kind == domain.CertKindOther) && before.Name != after.Name
	return before.Kind != after.Kind ||
		nameChangedOnOther ||
		before.Issuer != after.Issuer ||
		before.CertificateNo != after.CertificateNo ||
		before.OCOPStars != after.OCOPStars ||
		before.DocumentCID != after.DocumentCID ||
		!sameTime(before.IssuedAt, after.IssuedAt) ||
		!sameTime(before.ExpiresAt, after.ExpiresAt)
}

func sameTime(a, b *time.Time) bool {
	switch {
	case a == nil && b == nil:
		return true
	case a == nil || b == nil:
		return false
	default:
		return a.Equal(*b)
	}
}

func validateCertKind(kind string) (string, error) {
	switch normalized := strings.ToLower(strings.TrimSpace(kind)); normalized {
	case domain.CertKindOCOP, domain.CertKindVietGAP, domain.CertKindGlobalGAP,
		domain.CertKindOrganic, domain.CertKindHACCP, domain.CertKindOther:
		return normalized, nil
	case "":
		return "", fmt.Errorf("%w: certification kind is required", ErrInvalidProduct)
	default:
		return "", fmt.Errorf("%w: unknown certification kind %q", ErrInvalidProduct, kind)
	}
}

// normalizeMedia drops clips with no CID; nothing else about them is checked
// here because the upload endpoint already refused anything it could not store.
func normalizeMedia(inputs []MediaInput) []domain.MediaRef {
	result := make([]domain.MediaRef, 0, len(inputs))
	for _, input := range inputs {
		cid := strings.TrimSpace(input.CID)
		if cid == "" {
			continue
		}
		duration := input.DurationSec
		if duration < 0 {
			duration = 0
		}
		size := input.SizeBytes
		if size < 0 {
			size = 0
		}
		result = append(result, domain.MediaRef{
			CID:         cid,
			ContentType: strings.ToLower(strings.TrimSpace(input.ContentType)),
			Title:       strings.TrimSpace(input.Title),
			DurationSec: duration,
			SizeBytes:   size,
		})
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// ReviewCertification records an admin's verdict on one label.
//
// It bumps the product version and logs the whole product before and after,
// like every other mutation, so a verified badge is as traceable as a price
// change and can be shown to have been granted by a named admin.
func (s *Service) ReviewCertification(ctx context.Context, input ReviewCertificationInput) (domain.Product, error) {
	productID := strings.TrimSpace(input.ProductID)
	certID := strings.TrimSpace(input.CertID)
	if productID == "" || certID == "" {
		return domain.Product{}, fmt.Errorf("%w: productId and certId are required", ErrInvalidProduct)
	}
	status, err := validateCertStatus(input.Status)
	if err != nil {
		return domain.Product{}, err
	}
	if input.ExpectedVersion <= 0 {
		return domain.Product{}, ErrVersionConflict
	}
	if s.products == nil || s.users == nil {
		return domain.Product{}, fmt.Errorf("certification review dependencies are not configured")
	}
	if err := s.ensureAdmin(ctx, input.ModeratorUserID); err != nil {
		return domain.Product{}, err
	}
	existing, err := s.products.GetByID(ctx, productID)
	if err != nil || existing.ProductID == "" {
		return domain.Product{}, ErrNotFound
	}
	if existing.Version != input.ExpectedVersion {
		return domain.Product{}, ErrVersionConflict
	}

	index := -1
	for i, cert := range existing.Certifications {
		if cert.CertID == certID {
			index = i
			break
		}
	}
	if index < 0 {
		return domain.Product{}, ErrNotFound
	}
	note := strings.TrimSpace(input.ReviewNote)
	if status == domain.CertStatusRejected && note == "" {
		// A rejection the seller cannot read is a dead end for them.
		return domain.Product{}, fmt.Errorf("%w: reviewNote is required when rejecting a certification", ErrInvalidProduct)
	}

	before := existing
	// The slice has to be copied before the element is written: existing and
	// before share the backing array, so editing in place would change the
	// "before" side of the audit payload too.
	certifications := make([]domain.Certification, len(existing.Certifications))
	copy(certifications, existing.Certifications)
	now := s.now().UTC()
	certifications[index].Status = status
	certifications[index].ReviewNote = note
	certifications[index].ReviewedByUserID = strings.TrimSpace(input.ModeratorUserID)
	certifications[index].ReviewedAt = &now
	existing.Certifications = certifications
	existing.Version++
	existing.UpdatedAt = now

	if err := s.products.Save(ctx, existing); err != nil {
		return domain.Product{}, err
	}
	if err := s.logMutation(ctx, existing.Certifications[index].ReviewedByUserID, existing.ProductID, existing.Version,
		"product.certification.reviewed", audit.MutationPayload{Before: before, After: existing}, status, note); err != nil {
		return domain.Product{}, err
	}
	notificationsvc.Notify(ctx, s.notifier, notificationsvc.CreateInput{
		UserID:       existing.OwnerUserID,
		Kind:         domain.NotificationCertificationReviewed,
		Title:        fmt.Sprintf("Chứng nhận %q của sản phẩm %q: %s", certifications[index].Kind, existing.Name, vietnameseCertStatus(status)),
		Body:         note,
		ResourceType: "product",
		ResourceID:   existing.ProductID,
	})
	return existing, nil
}

func vietnameseCertStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case domain.CertStatusVerified:
		return "đã được xác minh"
	case domain.CertStatusRejected:
		return "không được duyệt"
	case domain.CertStatusPending:
		return "đang chờ xem xét"
	default:
		return "đã được cập nhật"
	}
}

func validateCertStatus(status string) (string, error) {
	switch normalized := strings.ToLower(strings.TrimSpace(status)); normalized {
	case domain.CertStatusVerified, domain.CertStatusRejected, domain.CertStatusPending:
		return normalized, nil
	default:
		return "", fmt.Errorf("%w: status must be one of %s, %s, %s", ErrInvalidProduct,
			domain.CertStatusPending, domain.CertStatusVerified, domain.CertStatusRejected)
	}
}

// CertificationView is one claimed label with enough of its product and shop
// around it for a reviewer to judge it without opening three more screens.
type CertificationView struct {
	domain.Certification

	ProductID       string
	ProductName     string
	ProductVersion  int
	ShopID          string
	ShopName        string
	OwnerUserID     string
	ProductStatus   string
	ProductUpdated  time.Time
	CertificateHint string
}

// ListCertifications gathers claimed labels across every shop for the review
// queue. An empty status means all of them.
//
// ponytail: reads the whole product collection and filters in Go, the same way
// the admin dashboard counts. The catalogue is small enough that a dedicated
// index would be premature; move to an aggregation if it stops being.
func (s *Service) ListCertifications(ctx context.Context, moderatorUserID, status string) ([]CertificationView, error) {
	if s.products == nil || s.users == nil {
		return nil, fmt.Errorf("certification review dependencies are not configured")
	}
	if err := s.ensureAdmin(ctx, moderatorUserID); err != nil {
		return nil, err
	}
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" {
		if _, err := validateCertStatus(status); err != nil {
			return nil, err
		}
	}

	products, err := s.products.List(ctx, repository.ProductListFilter{})
	if err != nil {
		return nil, err
	}

	shopNames := map[string]string{}
	views := make([]CertificationView, 0)
	for _, product := range products {
		if product.Status == ProductStatusDeleted {
			continue
		}
		for _, cert := range product.Certifications {
			if status != "" && cert.Status != status {
				continue
			}
			views = append(views, CertificationView{
				Certification:  cert,
				ProductID:      product.ProductID,
				ProductName:    product.Name,
				ProductVersion: product.Version,
				ShopID:         product.ShopID,
				ShopName:       s.shopName(ctx, shopNames, product.ShopID),
				OwnerUserID:    product.OwnerUserID,
				ProductStatus:  product.Status,
				ProductUpdated: product.UpdatedAt,
			})
		}
	}

	// Oldest claim first: a queue that shows the newest submission on top
	// leaves the first seller who applied waiting the longest.
	sort.Slice(views, func(i, j int) bool {
		left, right := views[i], views[j]
		if !left.ProductUpdated.Equal(right.ProductUpdated) {
			return left.ProductUpdated.Before(right.ProductUpdated)
		}
		return left.CertID < right.CertID
	})
	return views, nil
}

// shopName resolves a shop's display name once per queue, caching it because
// one shop usually owns several of the claims in the list.
func (s *Service) shopName(ctx context.Context, cache map[string]string, shopID string) string {
	if name, ok := cache[shopID]; ok {
		return name
	}
	name := ""
	if s.shops != nil {
		if shop, err := s.shops.GetByID(ctx, shopID); err == nil {
			name = shop.Name
		}
	}
	cache[shopID] = name
	return name
}
