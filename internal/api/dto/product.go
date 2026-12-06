package dto

import "time"

// SpecItem is one row of the product specification table.
type SpecItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// DescBlock is one block of the long-form description.
type DescBlock struct {
	// heading | paragraph | bullets | image
	Type    string   `json:"type"`
	Text    string   `json:"text,omitempty"`
	Items   []string `json:"items,omitempty"`
	CID     string   `json:"cid,omitempty"`
	Caption string   `json:"caption,omitempty"`
}

// Certification is one label claimed for a product.
//
// Status, reviewNote and the reviewer fields are read-only: they are sent to
// clients but ignored on the way in, because the seller filling this form is
// the one party who must not be able to mark their own label verified.
type Certification struct {
	CertID string `json:"certId,omitempty"`

	// ocop | vietgap | globalgap | organic | haccp | other
	Kind          string `json:"kind"`
	Name          string `json:"name,omitempty"`
	Issuer        string `json:"issuer,omitempty"`
	CertificateNo string `json:"certificateNo,omitempty"`

	// 1-5, only for ocop.
	OCOPStars int `json:"ocopStars,omitempty"`

	IssuedAt    *time.Time `json:"issuedAt,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	DocumentCID string     `json:"documentCid,omitempty"`

	Status           string     `json:"status,omitempty"`
	ReviewNote       string     `json:"reviewNote,omitempty"`
	ReviewedByUserID string     `json:"reviewedByUserId,omitempty"`
	ReviewedAt       *time.Time `json:"reviewedAt,omitempty"`

	// Expired is computed from expiresAt at read time so a client does not have
	// to decide what "now" means, and a lapsed certificate cannot be displayed
	// as current by a client that forgot to check the date.
	Expired bool `json:"expired,omitempty"`
}

// MediaRef is one video or audio clip attached to a product.
type MediaRef struct {
	CID         string `json:"cid"`
	ContentType string `json:"contentType,omitempty"`
	Title       string `json:"title,omitempty"`
	DurationSec int    `json:"durationSec,omitempty"`
	SizeBytes   int64  `json:"sizeBytes,omitempty"`
}

type ReviewCertificationRequest struct {
	ExpectedVersion int    `json:"expectedVersion"`
	Status          string `json:"status"`
	ReviewNote      string `json:"reviewNote"`
}

type UpsertProductRequest struct {
	// Why this change is being made. Required on update and delete.
	ChangeReason string `json:"changeReason"`

	ProductID       string          `json:"productId"`
	ExpectedVersion int             `json:"expectedVersion"`
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	Category        string          `json:"category"`
	Tags            []string        `json:"tags"`
	ImageURLs       []string        `json:"imageUrls"`
	Specs           []SpecItem      `json:"specs"`
	DescBlocks      []DescBlock     `json:"descBlocks"`
	Certifications  []Certification `json:"certifications"`
	Videos          []MediaRef      `json:"videos"`
	Audios          []MediaRef      `json:"audios"`
	FreshnessNote   string          `json:"freshnessNote"`
	FreshnessScore  float64         `json:"freshnessScore"`
	Price           float64         `json:"price"`
	Unit            string          `json:"unit,omitempty"`
	Currency        string          `json:"currency"`
	Status          string          `json:"status"`
}

type BulkUpsertProductRequest struct {
	Items []UpsertProductRequest `json:"items"`
}

type ModerateProductRequest struct {
	ExpectedVersion int    `json:"expectedVersion"`
	Status          string `json:"status"`
	ModerationNote  string `json:"moderationNote"`
}

type ProductResponse struct {
	ProductID         string          `json:"productId"`
	ShopID            string          `json:"shopId"`
	OwnerUserID       string          `json:"ownerUserId"`
	Name              string          `json:"name"`
	Description       string          `json:"description"`
	Category          string          `json:"category"`
	Tags              []string        `json:"tags"`
	ImageURLs         []string        `json:"imageUrls"`
	Specs             []SpecItem      `json:"specs,omitempty"`
	DescBlocks        []DescBlock     `json:"descBlocks,omitempty"`
	Certifications    []Certification `json:"certifications,omitempty"`
	Videos            []MediaRef      `json:"videos,omitempty"`
	Audios            []MediaRef      `json:"audios,omitempty"`
	FreshnessNote     string          `json:"freshnessNote"`
	FreshnessScore    float64         `json:"freshnessScore"`
	Price             float64         `json:"price"`
	Unit              string          `json:"unit,omitempty"`
	Currency          string          `json:"currency"`
	Status            string          `json:"status"`
	Version           int             `json:"version"`
	ModeratedByUserID string          `json:"moderatedByUserId,omitempty"`
	ModerationNote    string          `json:"moderationNote,omitempty"`
	ModeratedAt       *time.Time      `json:"moderatedAt,omitempty"`
	CreatedAt         time.Time       `json:"createdAt"`
	UpdatedAt         time.Time       `json:"updatedAt"`
}

type ProductListResponse struct {
	Items []ProductResponse `json:"items"`
}

type CreateProductFreshnessReportRequest struct {
	Score      float64 `json:"score"`
	Category   string  `json:"category"`
	Confidence float64 `json:"confidence"`
	Comment    string  `json:"comment"`
	ImageHash  string  `json:"imageHash"`
	ImageCID   string  `json:"imageCid"`

	// "manual" or "device". Anything else is read as manual.
	ScoreSource string `json:"scoreSource"`
}

type ModerateProductFreshnessReportRequest struct {
	ExpectedVersion int    `json:"expectedVersion"`
	Status          string `json:"status"`
	ModerationNote  string `json:"moderationNote"`
}

type ProductFreshnessReportResponse struct {
	ReportID       string `json:"reportId"`
	ProductID      string `json:"productId"`
	ShopID         string `json:"shopId"`
	ReporterUserID string `json:"reporterUserId"`
	Status         string `json:"status"`
	ReviewStatus   string `json:"reviewStatus,omitempty"`
	ScoreSource    string `json:"scoreSource,omitempty"`

	// The server's own re-score, sent alongside the reporter's so a client can
	// show both. Omitted until the review has actually run - an absent aiScore
	// means "not checked yet", which is not the same as a score of 0.
	AIScore      float64 `json:"aiScore,omitempty"`
	AICategory   string  `json:"aiCategory,omitempty"`
	AIConfidence float64 `json:"aiConfidence,omitempty"`
	ReviewNote   string  `json:"reviewNote,omitempty"`

	ReviewedAt        *time.Time `json:"reviewedAt,omitempty"`
	ChainAnchorStatus string     `json:"chainAnchorStatus,omitempty"`
	ChainTxHash       string     `json:"chainTxHash,omitempty"`
	Version           int        `json:"version"`
	Score             float64    `json:"score"`
	Category          string     `json:"category"`
	Confidence        float64    `json:"confidence"`
	Comment           string     `json:"comment"`
	ImageHash         string     `json:"imageHash"`
	ImageCID          string     `json:"imageCid,omitempty"`
	ModeratedByUserID string     `json:"moderatedByUserId,omitempty"`
	ModerationNote    string     `json:"moderationNote,omitempty"`
	ModeratedAt       *time.Time `json:"moderatedAt,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
}

type ProductFreshnessReportListResponse struct {
	Items      []ProductFreshnessReportResponse `json:"items"`
	Pagination PaginationResponse               `json:"pagination"`
}

// CertificationQueueItem is one claimed label plus the product and shop it
// belongs to, so the review screen does not have to fetch either.
type CertificationQueueItem struct {
	Certification
	ProductID      string    `json:"productId"`
	ProductName    string    `json:"productName"`
	ProductVersion int       `json:"productVersion"`
	ProductStatus  string    `json:"productStatus"`
	ShopID         string    `json:"shopId"`
	ShopName       string    `json:"shopName,omitempty"`
	OwnerUserID    string    `json:"ownerUserId"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

type CertificationQueueResponse struct {
	Items []CertificationQueueItem `json:"items"`
}
