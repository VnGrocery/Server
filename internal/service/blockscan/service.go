package blockscan

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	"vngrocery/internal/service/integrity"
	"vngrocery/pkg/besu"
)

var ErrNotFound = errors.New("not found")
var ErrChainUnavailable = errors.New("blockchain explorer is not enabled")

// ExplorerChain is the subset of besu.Client used by the Blockscan explorer.
type ExplorerChain interface {
	NodeInfo(ctx context.Context) (besu.NodeInfo, error)
	GetLatestBlocks(ctx context.Context, count int) ([]besu.BlockDetail, error)
	GetBlockByNumber(ctx context.Context, number int64, fullTx bool) (*besu.BlockDetail, error)
	GetBlockByHash(ctx context.Context, hash string, fullTx bool) (*besu.BlockDetail, error)
	GetTransaction(ctx context.Context, txHash string) (*besu.TransactionDetail, error)
	GetLatest(ctx context.Context, recordID string) (besu.LatestRecord, error)
}

type AnchorSummary struct {
	TotalAnchored     int `json:"totalAnchored"`
	TotalPending      int `json:"totalPending"`
	TotalMismatch     int `json:"totalMismatch"`
	TotalRevoked      int `json:"totalRevoked"`
	PledgesTotal      int `json:"pledgesTotal"`
	PledgesAnchored   int `json:"pledgesAnchored"`
	ShopsTotal        int `json:"shopsTotal"`
	ShopsAnchored     int `json:"shopsAnchored"`
	FreshnessTotal    int `json:"freshnessTotal"`
	FreshnessAnchored int `json:"freshnessAnchored"`
}

type AnchoredItem struct {
	RecordID          string     `json:"recordId"`
	RecordType        string     `json:"recordType"`
	EntityID          string     `json:"entityId"`
	ShopID            string     `json:"shopId,omitempty"`
	ShopName          string     `json:"shopName,omitempty"`
	ProductID         string     `json:"productId,omitempty"`
	ProductName       string     `json:"productName,omitempty"`
	BundleID          string     `json:"bundleId,omitempty"`
	Title             string     `json:"title"`
	Subtitle          string     `json:"subtitle,omitempty"`
	Version           int        `json:"version"`
	DataHash          string     `json:"dataHash"`
	ChainTxHash       string     `json:"chainTxHash,omitempty"`
	ChainBlockNumber  int64      `json:"chainBlockNumber"`
	ChainAnchorStatus string     `json:"chainAnchorStatus"`
	IntegrityStatus   string     `json:"integrityStatus"`
	ChainAnchorTime   *time.Time `json:"chainAnchorTime,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
}

type OverviewResponse struct {
	GeneratedAt   time.Time          `json:"generatedAt"`
	ChainEnabled  bool               `json:"chainEnabled"`
	Node          besu.NodeInfo      `json:"node"`
	Summary       AnchorSummary      `json:"summary"`
	LatestBlocks  []besu.BlockDetail `json:"latestBlocks"`
	LatestAnchors []AnchoredItem     `json:"latestAnchors"`
}

type BlockResponse struct {
	Block   *besu.BlockDetail `json:"block"`
	Anchors []AnchoredItem    `json:"anchors"`
}

type RecordVerification struct {
	RecordID          string         `json:"recordId"`
	RecordType        string         `json:"recordType"`
	FoundInDB         bool           `json:"foundInDb"`
	FoundOnChain      bool           `json:"foundOnChain"`
	OnChainMatch      bool           `json:"onChainMatch"`
	ComputedMatchesDB bool           `json:"computedMatchesDb"`
	StoredDataHash    string         `json:"storedDataHash,omitempty"`
	ComputedDataHash  string         `json:"computedDataHash,omitempty"`
	OnChainDataHash   string         `json:"onChainDataHash,omitempty"`
	OnChainVersion    int            `json:"onChainVersion,omitempty"`
	OnChainTimestamp  *time.Time     `json:"onChainTimestamp,omitempty"`
	OnChainRevoked    bool           `json:"onChainRevoked"`
	StatusReason      string         `json:"statusReason"`
	Item              *AnchoredItem  `json:"item,omitempty"`
	Metadata          map[string]any `json:"metadata,omitempty"`
}

type TransactionResponse struct {
	Transaction *besu.TransactionDetail `json:"transaction"`
	Record      *RecordVerification     `json:"record,omitempty"`
}

type SearchResponse struct {
	Query       string               `json:"query"`
	Kind        string               `json:"kind"`
	Block       *BlockResponse       `json:"block,omitempty"`
	Transaction *TransactionResponse `json:"transaction,omitempty"`
	Record      *RecordVerification  `json:"record,omitempty"`
	Matches     []AnchoredItem       `json:"matches,omitempty"`
}

type Service struct {
	chain    ExplorerChain
	pledges  repository.PledgeRepository
	shops    repository.ShopRepository
	products repository.ProductRepository
	reports  repository.ProductFreshnessReportRepository
	now      func() time.Time
}

func NewService(
	chain ExplorerChain,
	pledges repository.PledgeRepository,
	shops repository.ShopRepository,
	products repository.ProductRepository,
	reports repository.ProductFreshnessReportRepository,
) *Service {
	return &Service{
		chain:    chain,
		pledges:  pledges,
		shops:    shops,
		products: products,
		reports:  reports,
		now:      time.Now,
	}
}

type catalogIndex struct {
	shopsByID     map[string]domain.Shop
	productsByID  map[string]domain.Product
	pledgesByID   map[string]domain.Pledge
	pledgesByLot  map[string]domain.Pledge
	reportsByID   map[string]domain.ProductFreshnessReport
	items         []AnchoredItem
	itemsByTxHash map[string]AnchoredItem
	itemsByBlock  map[int64][]AnchoredItem
	summary       AnchorSummary
}

func (s *Service) Overview(ctx context.Context, blockLimit, anchorLimit int, recordType string) (OverviewResponse, error) {
	if blockLimit <= 0 {
		blockLimit = 10
	}
	if blockLimit > 25 {
		blockLimit = 25
	}
	if anchorLimit <= 0 {
		anchorLimit = 100
	}
	if anchorLimit > 500 {
		anchorLimit = 500
	}

	idx := s.loadCatalog(ctx)

	resp := OverviewResponse{
		GeneratedAt:   s.now().UTC(),
		ChainEnabled:  s.chain != nil,
		Summary:       idx.summary,
		LatestBlocks:  []besu.BlockDetail{},
		LatestAnchors: []AnchoredItem{},
	}

	if s.chain != nil {
		nodeInfo, err := s.chain.NodeInfo(ctx)
		if err != nil {
			nodeInfo.Reachable = false
			if nodeInfo.Error == "" {
				nodeInfo.Error = err.Error()
			}
		}
		resp.Node = nodeInfo
		if nodeInfo.Reachable {
			if blocks, err := s.chain.GetLatestBlocks(ctx, blockLimit); err == nil && len(blocks) > 0 {
				resp.LatestBlocks = blocks
			}
		}
	}

	filterType := strings.TrimSpace(strings.ToLower(recordType))
	for _, item := range idx.items {
		if filterType != "" && filterType != "all" && item.RecordType != filterType {
			continue
		}
		resp.LatestAnchors = append(resp.LatestAnchors, item)
		if len(resp.LatestAnchors) >= anchorLimit {
			break
		}
	}

	return resp, nil
}

func (s *Service) GetBlock(ctx context.Context, ref string) (*BlockResponse, error) {
	if s.chain == nil {
		return nil, ErrChainUnavailable
	}
	cleaned := strings.TrimPrefix(strings.TrimSpace(ref), "#")
	if cleaned == "" {
		return nil, fmt.Errorf("block reference is required")
	}

	var (
		block *besu.BlockDetail
		err   error
	)
	lower := strings.ToLower(cleaned)
	switch {
	case lower == "latest":
		block, err = s.chain.GetBlockByNumber(ctx, -1, true)
	case strings.HasPrefix(lower, "0x") && len(lower) == 66:
		block, err = s.chain.GetBlockByHash(ctx, cleaned, true)
	case strings.HasPrefix(lower, "0x"):
		num, parseErr := strconv.ParseInt(strings.TrimPrefix(lower, "0x"), 16, 64)
		if parseErr != nil || num < 0 {
			return nil, fmt.Errorf("invalid hex block number: %s", ref)
		}
		block, err = s.chain.GetBlockByNumber(ctx, num, true)
	default:
		num, parseErr := strconv.ParseInt(cleaned, 10, 64)
		if parseErr != nil || num < 0 {
			return nil, fmt.Errorf("invalid block number: %s", ref)
		}
		block, err = s.chain.GetBlockByNumber(ctx, num, true)
	}
	if err != nil {
		return nil, err
	}
	if block == nil {
		return nil, ErrNotFound
	}

	idx := s.loadCatalog(ctx)
	anchors := append([]AnchoredItem{}, idx.itemsByBlock[block.Number]...)
	seen := make(map[string]struct{}, len(anchors))
	for _, a := range anchors {
		seen[a.RecordID] = struct{}{}
	}
	for _, tx := range block.Transactions {
		if item, ok := idx.itemsByTxHash[strings.ToLower(tx.Hash)]; ok {
			if _, exists := seen[item.RecordID]; !exists {
				seen[item.RecordID] = struct{}{}
				anchors = append(anchors, item)
			}
		}
	}
	if anchors == nil {
		anchors = []AnchoredItem{}
	}
	return &BlockResponse{
		Block:   block,
		Anchors: anchors,
	}, nil
}

func (s *Service) GetTransaction(ctx context.Context, txHash string) (*TransactionResponse, error) {
	if s.chain == nil {
		return nil, ErrChainUnavailable
	}
	hash := strings.TrimSpace(txHash)
	if !strings.HasPrefix(strings.ToLower(hash), "0x") && len(hash) == 64 {
		hash = "0x" + hash
	}
	if len(hash) != 66 || !strings.HasPrefix(strings.ToLower(hash), "0x") {
		return nil, fmt.Errorf("invalid transaction hash")
	}

	tx, err := s.chain.GetTransaction(ctx, hash)
	if err != nil {
		return nil, err
	}
	if tx == nil {
		return nil, ErrNotFound
	}

	idx := s.loadCatalog(ctx)
	var recordID string
	if tx.Decoded != nil && strings.TrimSpace(tx.Decoded.RecordID) != "" {
		recordID = strings.TrimSpace(tx.Decoded.RecordID)
	} else if item, ok := idx.itemsByTxHash[strings.ToLower(tx.Hash)]; ok {
		recordID = item.RecordID
	}

	var verification *RecordVerification
	if recordID != "" {
		if v, vErr := s.verifyRecordWithIndex(ctx, recordID, idx); vErr == nil {
			verification = v
		}
	}

	return &TransactionResponse{
		Transaction: tx,
		Record:      verification,
	}, nil
}

func (s *Service) LookupRecord(ctx context.Context, rawID string) (*RecordVerification, error) {
	query := strings.TrimSpace(rawID)
	if query == "" {
		return nil, fmt.Errorf("recordId is required")
	}
	idx := s.loadCatalog(ctx)
	return s.verifyRecordWithIndex(ctx, query, idx)
}

func (s *Service) Search(ctx context.Context, rawQuery string) (SearchResponse, error) {
	q := strings.TrimSpace(rawQuery)
	if q == "" {
		return SearchResponse{Query: q, Kind: "not_found"}, nil
	}

	cleanedBlock := strings.TrimPrefix(q, "#")
	if strings.EqualFold(cleanedBlock, "latest") || isAllDigits(cleanedBlock) {
		if blk, err := s.GetBlock(ctx, cleanedBlock); err == nil && blk != nil {
			return SearchResponse{Query: q, Kind: "block", Block: blk}, nil
		}
	}

	lower := strings.ToLower(q)
	if strings.HasPrefix(lower, "0x") && len(lower) == 66 {
		if tx, err := s.GetTransaction(ctx, q); err == nil && tx != nil {
			return SearchResponse{Query: q, Kind: "tx", Transaction: tx}, nil
		}
		if blk, err := s.GetBlock(ctx, q); err == nil && blk != nil {
			return SearchResponse{Query: q, Kind: "block", Block: blk}, nil
		}
	}

	idx := s.loadCatalog(ctx)
	hexHash := strings.TrimPrefix(lower, "0x")
	if len(hexHash) == 64 && isHex(hexHash) {
		for _, item := range idx.items {
			if strings.EqualFold(strings.TrimPrefix(item.DataHash, "0x"), hexHash) {
				if rec, err := s.verifyRecordWithIndex(ctx, item.RecordID, idx); err == nil {
					return SearchResponse{Query: q, Kind: "record", Record: rec}, nil
				}
			}
		}
		if !strings.HasPrefix(lower, "0x") {
			if tx, err := s.GetTransaction(ctx, "0x"+hexHash); err == nil && tx != nil {
				return SearchResponse{Query: q, Kind: "tx", Transaction: tx}, nil
			}
			if blk, err := s.GetBlock(ctx, "0x"+hexHash); err == nil && blk != nil {
				return SearchResponse{Query: q, Kind: "block", Block: blk}, nil
			}
		}
	}

	if rec, err := s.verifyRecordWithIndex(ctx, q, idx); err == nil && (rec.FoundInDB || rec.FoundOnChain) {
		return SearchResponse{Query: q, Kind: "record", Record: rec}, nil
	}

	matches := make([]AnchoredItem, 0)
	for _, item := range idx.items {
		if strings.Contains(strings.ToLower(item.RecordID), lower) ||
			strings.Contains(strings.ToLower(item.EntityID), lower) ||
			strings.Contains(strings.ToLower(item.BundleID), lower) ||
			strings.Contains(strings.ToLower(item.Title), lower) ||
			strings.Contains(strings.ToLower(item.ShopName), lower) ||
			strings.Contains(strings.ToLower(item.ProductName), lower) ||
			strings.Contains(strings.ToLower(item.ChainTxHash), lower) {
			matches = append(matches, item)
			if len(matches) >= 20 {
				break
			}
		}
	}
	if len(matches) == 1 {
		if rec, err := s.verifyRecordWithIndex(ctx, matches[0].RecordID, idx); err == nil {
			return SearchResponse{Query: q, Kind: "record", Record: rec}, nil
		}
	}
	if len(matches) > 1 {
		return SearchResponse{Query: q, Kind: "matches", Matches: matches}, nil
	}

	return SearchResponse{Query: q, Kind: "not_found"}, nil
}

func (s *Service) verifyRecordWithIndex(ctx context.Context, query string, idx catalogIndex) (*RecordVerification, error) {
	recordID := strings.TrimSpace(query)
	recordType := "unknown"

	var (
		pledge     *domain.Pledge
		shop       *domain.Shop
		report     *domain.ProductFreshnessReport
		item       *AnchoredItem
		storedHash string
		compHash   string
		metadata   map[string]any
	)

	switch {
	case strings.HasPrefix(recordID, "shop:"):
		recordType = "shop"
		id := strings.TrimPrefix(recordID, "shop:")
		if found, ok := idx.shopsByID[id]; ok {
			cp := found
			shop = &cp
		}
	case strings.HasPrefix(recordID, "freshness:"):
		recordType = "freshness_report"
		id := strings.TrimPrefix(recordID, "freshness:")
		if found, ok := idx.reportsByID[id]; ok {
			cp := found
			report = &cp
		}
	default:
		if found, ok := idx.pledgesByID[recordID]; ok {
			cp := found
			pledge = &cp
			recordType = "pledge"
		} else if found, ok := idx.pledgesByLot[strings.ToLower(recordID)]; ok {
			cp := found
			pledge = &cp
			recordID = cp.PledgeID
			recordType = "pledge"
		} else if found, ok := idx.shopsByID[recordID]; ok {
			cp := found
			shop = &cp
			recordID = "shop:" + cp.ShopID
			recordType = "shop"
		} else if found, ok := idx.reportsByID[recordID]; ok {
			cp := found
			report = &cp
			recordID = "freshness:" + cp.ReportID
			recordType = "freshness_report"
		}
	}

	result := &RecordVerification{
		RecordID:   recordID,
		RecordType: recordType,
	}

	switch {
	case pledge != nil:
		result.FoundInDB = true
		storedHash = pledge.DataHash
		if h, err := integrity.HashPledge(*pledge); err == nil {
			compHash = h
		}
		built := s.pledgeToItem(*pledge, idx.shopsByID, idx.productsByID)
		item = &built
		metadata = map[string]any{
			"pledgeId":   pledge.PledgeID,
			"bundleId":   pledge.BundleID,
			"shopId":     pledge.ShopID,
			"shopName":   built.ShopName,
			"productId":  pledge.ProductID,
			"score":      pledge.Score,
			"category":   pledge.Category,
			"confidence": pledge.Confidence,
			"imageCid":   pledge.ImageCID,
			"note":       pledge.Note,
			"version":    pledge.Version,
			"status":     pledge.Status,
		}
	case shop != nil:
		result.FoundInDB = true
		storedHash = shop.DataHash
		if h, err := integrity.HashShop(*shop); err == nil {
			compHash = h
		}
		built := shopToItem(*shop)
		item = &built
		metadata = map[string]any{
			"shopId":    shop.ShopID,
			"name":      shop.Name,
			"address":   shop.Address,
			"status":    shop.Status,
			"latitude":  shop.Latitude,
			"longitude": shop.Longitude,
			"version":   shop.Version,
		}
	case report != nil:
		result.FoundInDB = true
		storedHash = report.DataHash
		if h, err := integrity.HashFreshnessReport(*report); err == nil {
			compHash = h
		}
		built := s.reportToItem(*report, idx.shopsByID, idx.productsByID)
		item = &built
		metadata = map[string]any{
			"reportId":     report.ReportID,
			"shopId":       report.ShopID,
			"shopName":     built.ShopName,
			"productId":    report.ProductID,
			"productName":  built.ProductName,
			"score":        report.Score,
			"aiScore":      report.AIScore,
			"scoreSource":  report.ScoreSource,
			"reviewStatus": report.ReviewStatus,
			"category":     report.Category,
			"imageCid":     report.ImageCID,
			"version":      report.Version,
		}
	}

	result.StoredDataHash = storedHash
	result.ComputedDataHash = compHash
	result.Item = item
	result.Metadata = metadata
	if result.FoundInDB && storedHash != "" && compHash != "" {
		result.ComputedMatchesDB = sameHash(storedHash, compHash)
	}

	if s.chain != nil {
		latest, err := s.chain.GetLatest(ctx, recordID)
		if err != nil {
			result.StatusReason = "chain_unreachable"
			return result, nil
		}
		result.FoundOnChain = latest.IsPresent
		result.OnChainDataHash = latest.DataHash
		result.OnChainVersion = latest.Version
		result.OnChainTimestamp = latest.Timestamp
		result.OnChainRevoked = latest.IsRevoked
	}

	switch {
	case !result.FoundInDB && !result.FoundOnChain:
		result.StatusReason = "not_found"
	case result.FoundOnChain && result.OnChainRevoked:
		result.StatusReason = "revoked_on_chain"
	case result.FoundInDB && !result.FoundOnChain:
		result.StatusReason = "not_anchored_on_chain"
	case !result.FoundInDB && result.FoundOnChain:
		result.StatusReason = "on_chain_only"
	default:
		matchComputed := sameHash(compHash, result.OnChainDataHash)
		matchStored := storedHash == "" || sameHash(storedHash, result.OnChainDataHash)
		if matchComputed && matchStored {
			result.OnChainMatch = true
			result.StatusReason = "verified_match"
		} else if !matchComputed {
			result.StatusReason = "db_payload_modified"
		} else {
			result.StatusReason = "hash_mismatch"
		}
	}

	return result, nil
}

func (s *Service) loadCatalog(ctx context.Context) catalogIndex {
	idx := catalogIndex{
		shopsByID:     map[string]domain.Shop{},
		productsByID:  map[string]domain.Product{},
		pledgesByID:   map[string]domain.Pledge{},
		pledgesByLot:  map[string]domain.Pledge{},
		reportsByID:   map[string]domain.ProductFreshnessReport{},
		itemsByTxHash: map[string]AnchoredItem{},
		itemsByBlock:  map[int64][]AnchoredItem{},
	}

	var allShops []domain.Shop
	if s.shops != nil {
		if shops, err := s.shops.List(ctx, repository.ShopListFilter{}); err == nil {
			allShops = shops
			for _, shop := range shops {
				idx.shopsByID[shop.ShopID] = shop
				idx.summary.ShopsTotal++
				if shop.ChainAnchorStatus == integrity.ChainAnchorStatusAnchored {
					idx.summary.ShopsAnchored++
				}
				s.recordItem(&idx, shopToItem(shop))
			}
		}
	}

	if s.products != nil {
		if products, err := s.products.List(ctx, repository.ProductListFilter{}); err == nil {
			for _, p := range products {
				idx.productsByID[p.ProductID] = p
			}
		}
	}

	if s.pledges != nil {
		for _, shop := range allShops {
			pledges, err := s.pledges.ListByShopID(ctx, shop.ShopID)
			if err != nil {
				continue
			}
			for _, p := range pledges {
				if _, seen := idx.pledgesByID[p.PledgeID]; seen {
					continue
				}
				idx.pledgesByID[p.PledgeID] = p
				if p.BundleID != "" {
					idx.pledgesByLot[strings.ToLower(strings.TrimSpace(p.BundleID))] = p
				}
				idx.summary.PledgesTotal++
				if p.ChainAnchorStatus == integrity.ChainAnchorStatusAnchored {
					idx.summary.PledgesAnchored++
				}
				s.recordItem(&idx, s.pledgeToItem(p, idx.shopsByID, idx.productsByID))
			}
		}
	}

	if s.reports != nil {
		if reports, err := s.reports.List(ctx, repository.ProductFreshnessReportListFilter{}); err == nil {
			for _, r := range reports {
				idx.reportsByID[r.ReportID] = r
				idx.summary.FreshnessTotal++
				if r.ChainAnchorStatus == integrity.ChainAnchorStatusAnchored {
					idx.summary.FreshnessAnchored++
				}
				s.recordItem(&idx, s.reportToItem(r, idx.shopsByID, idx.productsByID))
			}
		}
	}

	sort.Slice(idx.items, func(i, j int) bool {
		a, b := idx.items[i], idx.items[j]
		if a.ChainBlockNumber != b.ChainBlockNumber {
			return a.ChainBlockNumber > b.ChainBlockNumber
		}
		ta := a.CreatedAt
		if a.ChainAnchorTime != nil {
			ta = *a.ChainAnchorTime
		}
		tb := b.CreatedAt
		if b.ChainAnchorTime != nil {
			tb = *b.ChainAnchorTime
		}
		if !ta.Equal(tb) {
			return ta.After(tb)
		}
		return a.RecordID > b.RecordID
	})

	return idx
}

func (s *Service) recordItem(idx *catalogIndex, item AnchoredItem) {
	switch item.IntegrityStatus {
	case integrity.IntegrityStatusMismatchDetected:
		idx.summary.TotalMismatch++
	case integrity.IntegrityStatusRevoked:
		idx.summary.TotalRevoked++
	}
	if item.ChainAnchorStatus == integrity.ChainAnchorStatusAnchored {
		idx.summary.TotalAnchored++
	} else if item.ChainAnchorStatus == integrity.ChainAnchorStatusPending {
		idx.summary.TotalPending++
	}

	if item.ChainTxHash == "" && item.DataHash == "" && item.ChainAnchorStatus == "" {
		return
	}
	idx.items = append(idx.items, item)
	if item.ChainTxHash != "" {
		idx.itemsByTxHash[strings.ToLower(item.ChainTxHash)] = item
	}
	if item.ChainBlockNumber > 0 {
		idx.itemsByBlock[item.ChainBlockNumber] = append(idx.itemsByBlock[item.ChainBlockNumber], item)
	}
}

func shopToItem(shop domain.Shop) AnchoredItem {
	title := strings.TrimSpace(shop.Name)
	if title == "" {
		title = shop.ShopID
	}
	return AnchoredItem{
		RecordID:          "shop:" + shop.ShopID,
		RecordType:        "shop",
		EntityID:          shop.ShopID,
		ShopID:            shop.ShopID,
		ShopName:          shop.Name,
		Title:             title,
		Subtitle:          shop.Address,
		Version:           shop.Version,
		DataHash:          shop.DataHash,
		ChainTxHash:       shop.ChainTxHash,
		ChainBlockNumber:  shop.ChainBlockNumber,
		ChainAnchorStatus: shop.ChainAnchorStatus,
		IntegrityStatus:   shop.IntegrityStatus,
		ChainAnchorTime:   shop.ChainAnchorTime,
		CreatedAt:         shop.CreatedAt,
	}
}

func (s *Service) pledgeToItem(p domain.Pledge, shops map[string]domain.Shop, products map[string]domain.Product) AnchoredItem {
	shopName := ""
	if sh, ok := shops[p.ShopID]; ok {
		shopName = sh.Name
	}
	productName := ""
	if prod, ok := products[p.ProductID]; ok {
		productName = prod.Name
	}
	title := productName
	if title == "" && p.BundleID != "" {
		title = "Lô " + p.BundleID
	}
	if title == "" {
		title = "Cam kết " + shortID(p.PledgeID)
	}
	subtitle := shopName
	if p.Score > 0 {
		scoreText := fmt.Sprintf("%.1f điểm", p.Score)
		if subtitle != "" {
			subtitle = subtitle + " · " + scoreText
		} else {
			subtitle = scoreText
		}
	}
	return AnchoredItem{
		RecordID:          p.PledgeID,
		RecordType:        "pledge",
		EntityID:          p.PledgeID,
		ShopID:            p.ShopID,
		ShopName:          shopName,
		ProductID:         p.ProductID,
		ProductName:       productName,
		BundleID:          p.BundleID,
		Title:             title,
		Subtitle:          subtitle,
		Version:           p.Version,
		DataHash:          p.DataHash,
		ChainTxHash:       p.ChainTxHash,
		ChainBlockNumber:  p.ChainBlockNumber,
		ChainAnchorStatus: p.ChainAnchorStatus,
		IntegrityStatus:   p.IntegrityStatus,
		ChainAnchorTime:   p.ChainAnchorTime,
		CreatedAt:         p.CreatedAt,
	}
}

func (s *Service) reportToItem(r domain.ProductFreshnessReport, shops map[string]domain.Shop, products map[string]domain.Product) AnchoredItem {
	shopName := ""
	if sh, ok := shops[r.ShopID]; ok {
		shopName = sh.Name
	}
	productName := ""
	if prod, ok := products[r.ProductID]; ok {
		productName = prod.Name
	}
	title := productName
	if title == "" {
		title = "Báo cáo " + shortID(r.ReportID)
	}
	subtitle := fmt.Sprintf("%.1f điểm (%s)", r.Score, r.ScoreSource)
	if shopName != "" {
		subtitle = shopName + " · " + subtitle
	}
	return AnchoredItem{
		RecordID:          "freshness:" + r.ReportID,
		RecordType:        "freshness_report",
		EntityID:          r.ReportID,
		ShopID:            r.ShopID,
		ShopName:          shopName,
		ProductID:         r.ProductID,
		ProductName:       productName,
		Title:             title,
		Subtitle:          subtitle,
		Version:           r.Version,
		DataHash:          r.DataHash,
		ChainTxHash:       r.ChainTxHash,
		ChainBlockNumber:  r.ChainBlockNumber,
		ChainAnchorStatus: r.ChainAnchorStatus,
		IntegrityStatus:   r.IntegrityStatus,
		ChainAnchorTime:   r.ChainAnchorTime,
		CreatedAt:         r.CreatedAt,
	}
}

func sameHash(a, b string) bool {
	ca := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(a)), "0x")
	cb := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(b)), "0x")
	return ca != "" && ca == cb
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func shortID(id string) string {
	if len(id) <= 10 {
		return id
	}
	return id[:10]
}
