package domain

import "time"

// SpecItem is one row of a product's specification table.
//
// A slice rather than a map: neither Firestore nor Mongo preserves the key
// order of a map, and the order of these rows is one the seller chose.
type SpecItem struct {
	Key   string `firestore:"key"`
	Value string `firestore:"value"`
}

const (
	DescBlockHeading   = "heading"
	DescBlockParagraph = "paragraph"
	DescBlockBullets   = "bullets"
	DescBlockImage     = "image"
)

// DescBlock is one block of the long-form description.
//
// Structured blocks rather than a rich-text HTML blob: the blob would have to
// be sanitised before it reached a buyer's screen, and - the reason that
// decides it here - two versions of one cannot be diffed, so the change log
// could not show what the seller actually altered.
type DescBlock struct {
	Type    string   `firestore:"type"`
	Text    string   `firestore:"text"`
	Items   []string `firestore:"items"`
	CID     string   `firestore:"cid"`
	Caption string   `firestore:"caption"`
}

// Certification kinds. OCOP is Vietnam's "mỗi xã một sản phẩm" grading scheme,
// which is scored in stars rather than held or not held, so it needs a number
// the other labels have no use for.
const (
	CertKindOCOP      = "ocop"
	CertKindVietGAP   = "vietgap"
	CertKindGlobalGAP = "globalgap"
	CertKindOrganic   = "organic"
	CertKindHACCP     = "haccp"
	CertKindOther     = "other"
)

// Certification review states, the same three words the freshness reports use.
const (
	CertStatusPending  = "pending_review"
	CertStatusVerified = "verified"
	CertStatusRejected = "rejected"
)

// Certification is one label a seller claims for a product.
//
// A claim, not a fact, until an admin has looked at DocumentCID: the seller
// types these in, so Status starts at pending_review and only moderation moves
// it. Sellers cannot set Status themselves - see normalizeCertifications.
type Certification struct {
	CertID string `firestore:"certId"`
	Kind   string `firestore:"kind"`

	// Name is what the label is called when Kind is other; for the known kinds
	// the client has its own wording and this is free-text detail.
	Name          string `firestore:"name"`
	Issuer        string `firestore:"issuer"`
	CertificateNo string `firestore:"certificateNo"`

	// OCOPStars is 1-5 and only meaningful for CertKindOCOP; zero elsewhere.
	OCOPStars int `firestore:"ocopStars"`

	IssuedAt  *time.Time `firestore:"issuedAt"`
	ExpiresAt *time.Time `firestore:"expiresAt"`

	// DocumentCID is the scanned certificate on IPFS. Without it there is
	// nothing for an admin to check, so an unverified claim stays a claim.
	DocumentCID string `firestore:"documentCid"`

	Status           string     `firestore:"status"`
	ReviewNote       string     `firestore:"reviewNote"`
	ReviewedByUserID string     `firestore:"reviewedByUserId"`
	ReviewedAt       *time.Time `firestore:"reviewedAt"`
}

// Expired reports whether the certificate's own validity window has passed.
//
// Separate from Status on purpose: a verified certificate that has lapsed is
// not a rejected one, and a buyer's screen needs different words for the two.
// A certificate with no expiry date never expires, which is how the paper ones
// without an end date behave.
func (c Certification) Expired(now time.Time) bool {
	return c.ExpiresAt != nil && now.After(*c.ExpiresAt)
}

// Trusted reports whether this label may be shown to a buyer as confirmed.
func (c Certification) Trusted(now time.Time) bool {
	return c.Status == CertStatusVerified && !c.Expired(now)
}

// MediaRef is one video or audio clip attached to a product.
//
// Stored by CID rather than URL for the same reason the images are: the CID is
// what gets hashed into the signed event, so a seller cannot swap the clip for
// another one after the fact and keep the hash.
type MediaRef struct {
	CID         string `firestore:"cid"`
	ContentType string `firestore:"contentType"`
	Title       string `firestore:"title"`

	// DurationSec and SizeBytes are what the uploader reported, kept so a
	// client can show the length before fetching the clip. Neither is verified
	// server-side, so neither is worth trusting for anything but a label.
	DurationSec int   `firestore:"durationSec"`
	SizeBytes   int64 `firestore:"sizeBytes"`
}

type Product struct {
	ProductID   string   `firestore:"productId"`
	ShopID      string   `firestore:"shopId"`
	OwnerUserID string   `firestore:"ownerUserId"`
	Name        string   `firestore:"name"`
	Description string   `firestore:"description"`
	Category    string   `firestore:"category"`
	Tags        []string `firestore:"tags"`
	ImageURLs   []string `firestore:"imageUrls"`

	// Fields of Product, deliberately, rather than a collection of their own:
	// every mutation logs the whole struct as the signed payload, so whatever
	// sits here is covered by the same chain as the price. Held outside it,
	// this would be an unsigned channel a seller could rewrite without
	// breaking a hash.
	//
	// Description stays alongside DescBlocks rather than being replaced by it:
	// the products already in the database carry their text there.
	Specs      []SpecItem  `firestore:"specs"`
	DescBlocks []DescBlock `firestore:"descBlocks"`

	// Certifications and the two media slices sit here for the same reason as
	// Specs: inside the struct the signed event covers them.
	Certifications []Certification `firestore:"certifications"`
	Videos         []MediaRef      `firestore:"videos"`
	Audios         []MediaRef      `firestore:"audios"`

	FreshnessNote     string     `firestore:"freshnessNote"`
	FreshnessScore    float64    `firestore:"freshnessScore"`
	Price             float64    `firestore:"price"`
	Unit              string     `firestore:"unit"`
	Currency          string     `firestore:"currency"`
	Status            string     `firestore:"status"`
	Version           int        `firestore:"version"`
	ModeratedByUserID string     `firestore:"moderatedByUserId"`
	ModerationNote    string     `firestore:"moderationNote"`
	ModeratedAt       *time.Time `firestore:"moderatedAt"`
	CreatedAt         time.Time  `firestore:"createdAt"`
	UpdatedAt         time.Time  `firestore:"updatedAt"`
}
