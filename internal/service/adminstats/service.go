// Package adminstats aggregates what the system actually recorded, for the
// admin dashboard.
//
// Two rules shape everything here. Counts are grouped by the values found in
// the data rather than by a hardcoded list of statuses, so a status nobody
// remembered still shows up and no category is invented for a value that never
// occurs. And money is only reported where money was recorded: there is no
// order, cart or checkout anywhere in this system, so there is no revenue to
// total, and the endpoint says so in the payload instead of printing a zero
// that would read as "no sales yet".
package adminstats

import (
	"context"
	"time"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
)

// EntityStats is a total plus however many breakdowns that entity has.
type EntityStats struct {
	Total int `json:"total"`

	// Keyed by the value found on the record. Empty values are grouped under
	// "unknown" rather than under "" so the dashboard has something to print.
	ByStatus  map[string]int `json:"byStatus,omitempty"`
	ByRole    map[string]int `json:"byRole,omitempty"`
	ByVerdict map[string]int `json:"byVerdict,omitempty"`

	// ByReviewStatus and Anchored only apply to freshness reports.
	ByReviewStatus map[string]int `json:"byReviewStatus,omitempty"`
	Anchored       int            `json:"anchored,omitempty"`
}

// MoneyStats is the whole monetary picture, which is smaller than it looks.
type MoneyStats struct {
	// HasCheckout is false and will stay false until an order model exists.
	// Sent explicitly so a client cannot read the zeros below as "no sales".
	HasCheckout bool `json:"hasCheckout"`

	// Currency for every amount in this struct.
	Currency string `json:"currency"`

	// GrossRevenue is absent, not zero. Nothing in this system records a sale.
	RevenueNote string `json:"revenueNote"`

	VouchersTotal   int `json:"vouchersTotal"`
	VouchersActive  int `json:"vouchersActive"`
	VouchersClaimed int `json:"vouchersClaimed"`

	// RedeemedTotal counts every voucher a buyer marked used.
	RedeemedTotal int `json:"redeemedTotal"`

	// RedeemedFixedValue is the only figure here that is genuinely an amount of
	// money: the face value of redeemed fixed-amount vouchers, added up.
	RedeemedFixedValue int `json:"redeemedFixedValue"`

	// RedeemedPercentCount is the redemptions whose value cannot be computed at
	// all - a percentage off nothing is nothing, and there is no order total to
	// apply it to. Reported as a count so the gap is visible rather than
	// silently folded into the amount above.
	RedeemedPercentCount int `json:"redeemedPercentCount"`
}

// Snapshot is one reading of the whole system.
type Snapshot struct {
	GeneratedAt time.Time `json:"generatedAt"`

	Users            EntityStats `json:"users"`
	Shops            EntityStats `json:"shops"`
	Products         EntityStats `json:"products"`
	Pledges          EntityStats `json:"pledges"`
	FreshnessReports EntityStats `json:"freshnessReports"`
	BuyerChecks      EntityStats `json:"buyerChecks"`
	Comments         EntityStats `json:"comments"`

	Money MoneyStats `json:"money"`

	// Partial lists which reads failed, so a dashboard never presents a number
	// that is short by a whole collection without saying so.
	Partial []string `json:"partial,omitempty"`
}

type Service struct {
	users        repository.UserRepository
	shops        repository.ShopRepository
	products     repository.ProductRepository
	pledges      repository.PledgeRepository
	reports      repository.ProductFreshnessReportRepository
	buyerChecks  repository.BuyerCheckRepository
	comments     repository.ProductCommentRepository
	vouchers     repository.VoucherRepository
	userVouchers repository.UserVoucherRepository
	now          func() time.Time
}

func (s *Service) SetPledgeRepository(pledges repository.PledgeRepository) {
	s.pledges = pledges
}

func NewService(
	users repository.UserRepository,
	shops repository.ShopRepository,
	products repository.ProductRepository,
	reports repository.ProductFreshnessReportRepository,
	buyerChecks repository.BuyerCheckRepository,
	comments repository.ProductCommentRepository,
	vouchers repository.VoucherRepository,
	userVouchers repository.UserVoucherRepository,
) *Service {
	return &Service{
		users:        users,
		shops:        shops,
		products:     products,
		reports:      reports,
		buyerChecks:  buyerChecks,
		comments:     comments,
		vouchers:     vouchers,
		userVouchers: userVouchers,
		now:          time.Now,
	}
}

// Snapshot reads every collection and counts.
//
// ponytail: counts in Go over full collection reads, not aggregation pipelines.
// One admin opening a dashboard is not a hot path, and a $group per entity would
// be eight query builders to maintain for the same numbers. Move to aggregation
// when a collection stops fitting comfortably in memory.
//
// A read that fails degrades that section to zero and names it in Partial rather
// than failing the request: an admin looking at a broken system still needs the
// parts that answer.
func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	snapshot := Snapshot{GeneratedAt: s.now().UTC()}

	if s.users != nil {
		users, err := s.users.List(ctx, repository.UserListFilter{})
		if err != nil {
			snapshot.Partial = append(snapshot.Partial, "users")
		} else {
			snapshot.Users.Total = len(users)
			snapshot.Users.ByRole = map[string]int{}
			snapshot.Users.ByStatus = map[string]int{}
			for _, user := range users {
				snapshot.Users.ByRole[bucket(user.Role)]++
				snapshot.Users.ByStatus[bucket(user.Status)]++
			}
		}
	}

	var allShops []domain.Shop
	if s.shops != nil {
		shops, err := s.shops.List(ctx, repository.ShopListFilter{})
		if err != nil {
			snapshot.Partial = append(snapshot.Partial, "shops")
		} else {
			allShops = shops
			snapshot.Shops.Total = len(shops)
			snapshot.Shops.ByStatus = map[string]int{}
			for _, shop := range shops {
				snapshot.Shops.ByStatus[bucket(shop.Status)]++
				if shop.ChainAnchorStatus == "anchored" {
					snapshot.Shops.Anchored++
				}
			}
		}
	}

	if s.pledges != nil {
		snapshot.Pledges.ByStatus = map[string]int{}
		seen := map[string]struct{}{}
		pledgeFailed := false
		for _, shop := range allShops {
			items, err := s.pledges.ListByShopID(ctx, shop.ShopID)
			if err != nil {
				pledgeFailed = true
				continue
			}
			for _, pledge := range items {
				if _, dup := seen[pledge.PledgeID]; dup {
					continue
				}
				seen[pledge.PledgeID] = struct{}{}
				snapshot.Pledges.Total++
				snapshot.Pledges.ByStatus[bucket(pledge.IntegrityStatus)]++
				if pledge.ChainAnchorStatus == "anchored" {
					snapshot.Pledges.Anchored++
				}
			}
		}
		if pledgeFailed {
			snapshot.Partial = append(snapshot.Partial, "pledges")
		}
	}

	if s.products != nil {
		products, err := s.products.List(ctx, repository.ProductListFilter{})
		if err != nil {
			snapshot.Partial = append(snapshot.Partial, "products")
		} else {
			snapshot.Products.Total = len(products)
			snapshot.Products.ByStatus = map[string]int{}
			for _, product := range products {
				snapshot.Products.ByStatus[bucket(product.Status)]++
			}
		}
	}

	if s.reports != nil {
		reports, err := s.reports.List(ctx, repository.ProductFreshnessReportListFilter{})
		if err != nil {
			snapshot.Partial = append(snapshot.Partial, "freshnessReports")
		} else {
			snapshot.FreshnessReports.Total = len(reports)
			snapshot.FreshnessReports.ByStatus = map[string]int{}
			snapshot.FreshnessReports.ByReviewStatus = map[string]int{}
			for _, report := range reports {
				snapshot.FreshnessReports.ByStatus[bucket(report.Status)]++
				snapshot.FreshnessReports.ByReviewStatus[bucket(report.ReviewStatus)]++
				if report.ChainAnchorStatus == "anchored" {
					snapshot.FreshnessReports.Anchored++
				}
			}
		}
	}

	if s.buyerChecks != nil {
		checks, err := s.buyerChecks.List(ctx, repository.BuyerCheckListFilter{})
		if err != nil {
			snapshot.Partial = append(snapshot.Partial, "buyerChecks")
		} else {
			snapshot.BuyerChecks.Total = len(checks)
			snapshot.BuyerChecks.ByStatus = map[string]int{}
			snapshot.BuyerChecks.ByVerdict = map[string]int{}
			for _, check := range checks {
				snapshot.BuyerChecks.ByStatus[bucket(check.Status)]++
				snapshot.BuyerChecks.ByVerdict[bucket(check.Verdict)]++
			}
		}
	}

	if s.comments != nil {
		comments, err := s.comments.List(ctx, repository.ProductCommentListFilter{})
		if err != nil {
			snapshot.Partial = append(snapshot.Partial, "comments")
		} else {
			snapshot.Comments.Total = len(comments)
			snapshot.Comments.ByStatus = map[string]int{}
			for _, comment := range comments {
				snapshot.Comments.ByStatus[bucket(comment.Status)]++
			}
		}
	}

	snapshot.Money = s.money(ctx, &snapshot)
	return snapshot, nil
}

func (s *Service) money(ctx context.Context, snapshot *Snapshot) MoneyStats {
	money := MoneyStats{
		HasCheckout: false,
		Currency:    "VND",
		RevenueNote: "Hệ thống chưa có giỏ hàng hay đơn hàng, nên không có doanh thu để tính. Số liệu tiền duy nhất được ghi nhận là giá trị ưu đãi cố định người mua đã dùng.",
	}

	vouchers := map[string]domain.Voucher{}
	if s.vouchers != nil {
		all, err := s.vouchers.ListAll(ctx)
		if err != nil {
			snapshot.Partial = append(snapshot.Partial, "vouchers")
		} else {
			money.VouchersTotal = len(all)
			for _, voucher := range all {
				vouchers[voucher.VoucherID] = voucher
				money.VouchersClaimed += voucher.ClaimedCount
				if voucher.Active {
					money.VouchersActive++
				}
			}
		}
	}

	if s.userVouchers != nil {
		redeemed, err := s.userVouchers.ListRedeemed(ctx)
		if err != nil {
			snapshot.Partial = append(snapshot.Partial, "userVouchers")
			return money
		}
		money.RedeemedTotal = len(redeemed)
		for _, claim := range redeemed {
			voucher, ok := vouchers[claim.VoucherID]
			if !ok {
				// The voucher was deleted or the list failed. Counting it as
				// zero value would understate nothing and overstate nothing;
				// counting it as an amount would be a guess.
				continue
			}
			if voucher.IsPercent {
				money.RedeemedPercentCount++
				continue
			}
			money.RedeemedFixedValue += voucher.DiscountValue
		}
	}
	return money
}

// bucket groups empty values under a printable key.
func bucket(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}
