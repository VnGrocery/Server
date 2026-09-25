package adminstats

import (
	"context"
	"testing"
	"time"

	"vngrocery/internal/domain"
)

type voucherRepoStub struct{ items []domain.Voucher }

func (r voucherRepoStub) Save(ctx context.Context, voucher domain.Voucher) error { return nil }
func (r voucherRepoStub) GetByID(ctx context.Context, voucherID string) (domain.Voucher, error) {
	return domain.Voucher{}, nil
}
func (r voucherRepoStub) GetByCode(ctx context.Context, code string) (domain.Voucher, error) {
	return domain.Voucher{}, nil
}
func (r voucherRepoStub) ListByShopID(ctx context.Context, shopID string) ([]domain.Voucher, error) {
	return nil, nil
}
func (r voucherRepoStub) ListActive(ctx context.Context) ([]domain.Voucher, error) { return nil, nil }
func (r voucherRepoStub) ClaimSlot(ctx context.Context, voucherID string) (bool, error) {
	return true, nil
}
func (r voucherRepoStub) ListAll(ctx context.Context) ([]domain.Voucher, error) { return r.items, nil }

type userVoucherRepoStub struct{ items []domain.UserVoucher }

func (r userVoucherRepoStub) Save(ctx context.Context, voucher domain.UserVoucher) error { return nil }
func (r userVoucherRepoStub) GetByID(ctx context.Context, id string) (domain.UserVoucher, error) {
	return domain.UserVoucher{}, nil
}
func (r userVoucherRepoStub) GetByUserAndVoucher(ctx context.Context, userID, voucherID string) (domain.UserVoucher, error) {
	return domain.UserVoucher{}, nil
}
func (r userVoucherRepoStub) ListByUserID(ctx context.Context, userID string) ([]domain.UserVoucher, error) {
	return nil, nil
}
func (r userVoucherRepoStub) ListRedeemed(ctx context.Context) ([]domain.UserVoucher, error) {
	return r.items, nil
}

// The figure that matters: a percentage discount has no value in dong without an
// order total, and there are no orders. It must never be added to the amount.
func TestMoneyKeepsPercentDiscountsOutOfTheAmount(t *testing.T) {
	used := time.Now().UTC()
	service := NewService(nil, nil, nil, nil, nil, nil,
		voucherRepoStub{items: []domain.Voucher{
			{VoucherID: "fixed", DiscountValue: 20000, ClaimedCount: 3, Active: true},
			{VoucherID: "percent", DiscountValue: 15, IsPercent: true, ClaimedCount: 2},
		}},
		userVoucherRepoStub{items: []domain.UserVoucher{
			{UserVoucherID: "a", VoucherID: "fixed", Used: true, UsedAt: &used},
			{UserVoucherID: "b", VoucherID: "fixed", Used: true, UsedAt: &used},
			{UserVoucherID: "c", VoucherID: "percent", Used: true, UsedAt: &used},
			{UserVoucherID: "d", VoucherID: "deleted-voucher", Used: true, UsedAt: &used},
		}},
	)

	snapshot, err := service.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	money := snapshot.Money
	if money.HasCheckout {
		t.Fatal("hasCheckout must stay false until an order model exists")
	}
	if money.RevenueNote == "" {
		t.Fatal("the payload has to say why there is no revenue figure")
	}
	if money.RedeemedFixedValue != 40000 {
		t.Fatalf("redeemedFixedValue = %d, want 40000 (two fixed vouchers of 20000)", money.RedeemedFixedValue)
	}
	if money.RedeemedPercentCount != 1 {
		t.Fatalf("redeemedPercentCount = %d, want 1", money.RedeemedPercentCount)
	}
	if money.RedeemedTotal != 4 {
		t.Fatalf("redeemedTotal = %d, want 4 including the claim whose voucher is gone", money.RedeemedTotal)
	}
	if money.VouchersTotal != 2 || money.VouchersActive != 1 || money.VouchersClaimed != 5 {
		t.Fatalf("voucher counts wrong: %+v", money)
	}
	if money.Currency != "VND" {
		t.Fatalf("currency = %q", money.Currency)
	}
}

// A nil repository is a section that was not wired, not a section that is empty.
// It must not invent buckets.
func TestSnapshotSkipsUnwiredSections(t *testing.T) {
	snapshot, err := NewService(nil, nil, nil, nil, nil, nil, nil, nil).Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snapshot.Users.Total != 0 || snapshot.Users.ByRole != nil {
		t.Fatalf("unwired users section produced %+v", snapshot.Users)
	}
	if snapshot.GeneratedAt.IsZero() {
		t.Fatal("generatedAt must be set")
	}
}
