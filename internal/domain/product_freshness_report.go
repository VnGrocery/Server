package domain

import "time"

type ProductFreshnessReport struct {
	ReportID       string `firestore:"reportId"`
	ProductID      string `firestore:"productId"`
	ShopID         string `firestore:"shopId"`
	ReporterUserID string `firestore:"reporterUserId"`
	Status         string `firestore:"status"`

	// ReviewStatus tracks how far the server-side re-score has got. Separate
	// from Status, which is the admin's moderation verdict: one is a processing
	// stage, the other a human decision, and merging them would leave
	// "rejected" ambiguous between "an admin hid it" and "the scores differed".
	ReviewStatus string `firestore:"reviewStatus"`

	// ScoreSource says where Score came from - a person dragging a slider, or a
	// model on the reporter's own phone. Neither is verifiable on its own,
	// which is why it is recorded rather than assumed: whoever reads this later
	// is entitled to know a device-produced number was never independently
	// checked until ReviewStatus says it was.
	ScoreSource string `firestore:"scoreSource"`

	// The re-score the server produced for the same image, kept alongside the
	// reporter's rather than replacing it. A report thrown out for disagreeing
	// is still evidence - of how far off this reporter was - and overwriting
	// Score would destroy the only record of that.
	AIScore      float64 `firestore:"aiScore"`
	AICategory   string  `firestore:"aiCategory"`
	AIConfidence float64 `firestore:"aiConfidence"`

	// ReviewAttempts counts scoring runs, not failures, so a report that has
	// exhausted its retry budget can be told apart from one nothing has
	// touched yet.
	ReviewAttempts int        `firestore:"reviewAttempts"`
	ReviewNote     string     `firestore:"reviewNote"`
	ReviewedAt     *time.Time `firestore:"reviewedAt"`

	// Anchoring state, same field names as EngagementCount so one reader can
	// follow both. Only a verified report ever gets ChainAnchorStatus set: a
	// disputed one is kept as evidence but must not reach the chain, because an
	// anchored hash is what the app presents as "đã ghi nhận on-chain".
	DataHash                 string     `firestore:"dataHash"`
	ChainTxHash              string     `firestore:"chainTxHash"`
	ChainBlockNumber         int64      `firestore:"chainBlockNumber"`
	ChainAnchorStatus        string     `firestore:"chainAnchorStatus"`
	ChainAnchorTime          *time.Time `firestore:"chainAnchorTime"`
	ChainAnchorAttempts      int        `firestore:"chainAnchorAttempts"`
	ChainAnchorNextAttemptAt *time.Time `firestore:"chainAnchorNextAttemptAt"`
	ChainAnchorLastError     string     `firestore:"chainAnchorLastError"`
	IntegrityStatus          string     `firestore:"integrityStatus"`

	Version           int        `firestore:"version"`
	Score             float64    `firestore:"score"`
	Category          string     `firestore:"category"`
	Confidence        float64    `firestore:"confidence"`
	Comment           string     `firestore:"comment"`
	ImageHash         string     `firestore:"imageHash"`
	ImageCID          string     `firestore:"imageCid"`
	ModeratedByUserID string     `firestore:"moderatedByUserId"`
	ModerationNote    string     `firestore:"moderationNote"`
	ModeratedAt       *time.Time `firestore:"moderatedAt"`
	CreatedAt         time.Time  `firestore:"createdAt"`
	UpdatedAt         time.Time  `firestore:"updatedAt"`
}

// Where a reporter's own score came from.
const (
	// FreshnessScoreSourceManual is a number the reporter chose by hand.
	FreshnessScoreSourceManual = "manual"

	// FreshnessScoreSourceDevice is a number a model on the reporter's phone
	// produced. It buys the reporter instant feedback and nothing more: the
	// server cannot tell a model's output from a typed-in number, so the score
	// that reaches the chain is always the server's own re-score.
	FreshnessScoreSourceDevice = "device"
)

// Review pipeline stages. A report goes pending_review -> verified | disputed,
// or lands in failed when scoring itself keeps breaking.
const (
	// FreshnessReviewPending is waiting for the server to score the image.
	FreshnessReviewPending = "pending_review"

	// FreshnessReviewVerified means the server's score agreed with the
	// reporter's to within the configured tolerance.
	FreshnessReviewVerified = "verified"

	// FreshnessReviewDisputed means it did not. The report is kept and shown to
	// admins; it is not shown to buyers as a valid score and it is not
	// anchored. Deleting it would throw away the evidence that this reporter
	// scores generously.
	FreshnessReviewDisputed = "disputed"

	// FreshnessReviewFailed means scoring errored more times than the retry
	// budget allows. That is an operator problem rather than the reporter's
	// fault, so it surfaces to admins instead of counting against them.
	FreshnessReviewFailed = "failed"
)

// NeedsReview reports whether the review worker should pick this report up.
func (r ProductFreshnessReport) NeedsReview() bool {
	return r.ReviewStatus == FreshnessReviewPending
}

// CountsAsEvidence reports whether a buyer should see this score at all.
//
// A pending report has not been checked yet and a disputed one failed its
// check; showing either as a freshness figure would be presenting an unverified
// number as a verified one.
func (r ProductFreshnessReport) CountsAsEvidence() bool {
	return r.ReviewStatus == FreshnessReviewVerified
}
