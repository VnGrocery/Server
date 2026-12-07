package blockscan

import (
	"context"
	"strings"
	"testing"
	"time"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	"vngrocery/internal/service/integrity"
	"vngrocery/pkg/besu"
)

type fakeChain struct {
	nodeInfo besu.NodeInfo
	blocks   map[int64]*besu.BlockDetail
	txs      map[string]*besu.TransactionDetail
	latest   map[string]besu.LatestRecord
}

func (f *fakeChain) NodeInfo(context.Context) (besu.NodeInfo, error) {
	return f.nodeInfo, nil
}

func (f *fakeChain) GetLatestBlocks(_ context.Context, count int) ([]besu.BlockDetail, error) {
	out := make([]besu.BlockDetail, 0, len(f.blocks))
	for _, b := range f.blocks {
		out = append(out, *b)
	}
	return out, nil
}

func (f *fakeChain) GetBlockByNumber(_ context.Context, number int64, _ bool) (*besu.BlockDetail, error) {
	if number < 0 {
		for _, b := range f.blocks {
			return b, nil
		}
		return nil, nil
	}
	return f.blocks[number], nil
}

func (f *fakeChain) GetBlockByHash(_ context.Context, hash string, _ bool) (*besu.BlockDetail, error) {
	for _, b := range f.blocks {
		if strings.EqualFold(b.Hash, hash) {
			return b, nil
		}
	}
	return nil, nil
}

func (f *fakeChain) GetTransaction(_ context.Context, txHash string) (*besu.TransactionDetail, error) {
	return f.txs[strings.ToLower(txHash)], nil
}

func (f *fakeChain) GetLatest(_ context.Context, recordID string) (besu.LatestRecord, error) {
	return f.latest[recordID], nil
}

type fakeShopRepo struct {
	shops []domain.Shop
}

func (r *fakeShopRepo) Save(context.Context, domain.Shop) error { return nil }
func (r *fakeShopRepo) GetByID(_ context.Context, id string) (domain.Shop, error) {
	for _, s := range r.shops {
		if s.ShopID == id {
			return s, nil
		}
	}
	return domain.Shop{}, nil
}
func (r *fakeShopRepo) List(context.Context, repository.ShopListFilter) ([]domain.Shop, error) {
	return r.shops, nil
}

type fakePledgeRepo struct {
	pledges []domain.Pledge
}

func (r *fakePledgeRepo) Save(context.Context, domain.Pledge) error { return nil }
func (r *fakePledgeRepo) GetByID(_ context.Context, id string) (domain.Pledge, error) {
	for _, p := range r.pledges {
		if p.PledgeID == id {
			return p, nil
		}
	}
	return domain.Pledge{}, nil
}
func (r *fakePledgeRepo) GetByBundleID(_ context.Context, lot string) (domain.Pledge, error) {
	for _, p := range r.pledges {
		if strings.EqualFold(p.BundleID, lot) {
			return p, nil
		}
	}
	return domain.Pledge{}, nil
}
func (r *fakePledgeRepo) ListByShopID(_ context.Context, shopID string) ([]domain.Pledge, error) {
	out := []domain.Pledge{}
	for _, p := range r.pledges {
		if p.ShopID == shopID {
			out = append(out, p)
		}
	}
	return out, nil
}
func (r *fakePledgeRepo) ListByChainAnchorStatus(context.Context, string, int) ([]domain.Pledge, error) {
	return r.pledges, nil
}

func TestBlockscanOverviewSearchAndVerification(t *testing.T) {
	ts := time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC)
	shop := domain.Shop{
		ShopID:            "shop-1",
		OwnerUserID:       "user-1",
		Name:              "Sạp Rau Sạch Đà Lạt",
		Address:           "Chợ Bến Thành",
		Status:            "active",
		Version:           1,
		ChainTxHash:       "0x" + strings.Repeat("aa", 32),
		ChainBlockNumber:  120,
		ChainAnchorStatus: integrity.ChainAnchorStatusAnchored,
		IntegrityStatus:   integrity.IntegrityStatusAnchored,
		ChainAnchorTime:   &ts,
		CreatedAt:         ts,
		UpdatedAt:         ts,
	}
	shopHash, err := integrity.HashShop(shop)
	if err != nil {
		t.Fatalf("HashShop failed: %v", err)
	}
	shop.DataHash = shopHash

	pledge := domain.Pledge{
		PledgeID:          "pledge-1",
		ShopID:            "shop-1",
		BundleID:          "lot-2026-001",
		CreatedByUserID:   "user-1",
		Status:            "active",
		Version:           1,
		Score:             9.2,
		Category:          "fresh",
		Confidence:        0.96,
		ImageHash:         strings.Repeat("11", 32),
		ChainTxHash:       "0x" + strings.Repeat("bb", 32),
		ChainBlockNumber:  125,
		ChainAnchorStatus: integrity.ChainAnchorStatusAnchored,
		IntegrityStatus:   integrity.IntegrityStatusAnchored,
		ChainAnchorTime:   &ts,
		CreatedAt:         ts,
		UpdatedAt:         ts,
	}
	pledgeHash, err := integrity.HashPledge(pledge)
	if err != nil {
		t.Fatalf("HashPledge failed: %v", err)
	}
	pledge.DataHash = pledgeHash

	chain := &fakeChain{
		nodeInfo: besu.NodeInfo{
			Reachable:       true,
			ChainID:         1337,
			BlockNumber:     125,
			Consensus:       "QBFT",
			ContractAddress: "0x42699a7612a82f1d9c36148af9c77354759b210b",
		},
		blocks: map[int64]*besu.BlockDetail{
			125: {
				Number:    125,
				Hash:      "0x" + strings.Repeat("cc", 32),
				Timestamp: &ts,
				TxCount:   1,
				Transactions: []besu.TxSummary{
					{Hash: pledge.ChainTxHash, Method: "commitHash"},
				},
			},
		},
		txs: map[string]*besu.TransactionDetail{
			strings.ToLower(pledge.ChainTxHash): {
				Hash:        pledge.ChainTxHash,
				BlockNumber: 125,
				Status:      "success",
				Decoded: &besu.DecodedContractCall{
					Method:   "commitHash",
					RecordID: pledge.PledgeID,
					DataHash: pledgeHash,
					Version:  1,
				},
			},
		},
		latest: map[string]besu.LatestRecord{
			pledge.PledgeID: {
				DataHash:  pledgeHash,
				Timestamp: &ts,
				Version:   1,
				IsPresent: true,
			},
			"shop:shop-1": {
				DataHash:  shopHash,
				Timestamp: &ts,
				Version:   1,
				IsPresent: true,
			},
		},
	}

	svc := NewService(chain, &fakePledgeRepo{pledges: []domain.Pledge{pledge}}, &fakeShopRepo{shops: []domain.Shop{shop}}, nil, nil)

	overview, err := svc.Overview(context.Background(), 10, 50, "")
	if err != nil {
		t.Fatalf("Overview failed: %v", err)
	}
	if overview.Summary.TotalAnchored != 2 || overview.Summary.PledgesAnchored != 1 || overview.Summary.ShopsAnchored != 1 {
		t.Fatalf("unexpected summary: %+v", overview.Summary)
	}
	if len(overview.LatestAnchors) != 2 || overview.LatestAnchors[0].RecordID != "pledge-1" {
		t.Fatalf("expected newest block first, got %+v", overview.LatestAnchors)
	}

	// Search by lot code (bundleId)
	searchLot, err := svc.Search(context.Background(), "lot-2026-001")
	if err != nil {
		t.Fatalf("Search by bundleId failed: %v", err)
	}
	if searchLot.Kind != "record" || searchLot.Record == nil || !searchLot.Record.OnChainMatch {
		t.Fatalf("expected verified record match for bundleId, got %+v", searchLot)
	}

	// Search by tx hash
	searchTx, err := svc.Search(context.Background(), pledge.ChainTxHash)
	if err != nil {
		t.Fatalf("Search by txHash failed: %v", err)
	}
	if searchTx.Kind != "tx" || searchTx.Transaction == nil || searchTx.Transaction.Record == nil || !searchTx.Transaction.Record.OnChainMatch {
		t.Fatalf("expected tx + verified record, got %+v", searchTx)
	}

	// Search by block number
	searchBlk, err := svc.Search(context.Background(), "#125")
	if err != nil {
		t.Fatalf("Search by block number failed: %v", err)
	}
	if searchBlk.Kind != "block" || searchBlk.Block == nil || len(searchBlk.Block.Anchors) != 1 {
		t.Fatalf("expected block with 1 anchor, got %+v", searchBlk)
	}
}
