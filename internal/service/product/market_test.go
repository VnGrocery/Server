package product

import (
	"context"
	"testing"
	"time"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
)

var marketNow = time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC)

func day(daysAgo int) time.Time { return marketNow.AddDate(0, 0, -daysAgo) }

func TestAverageSeriesAveragesWhatEachShopChargedAtTheTime(t *testing.T) {
	// Two shops. The second raises its price on day 10; before that the average
	// is (100+200)/2, after it is (100+300)/2.
	series := []marketSeries{
		{shopID: "a", points: []PricePoint{{At: day(20), Price: 100}}},
		{shopID: "b", points: []PricePoint{
			{At: day(20), Price: 200},
			{At: day(10), Price: 300},
		}},
	}

	averaged := averageSeries(series, marketNow, 30)

	if len(averaged) != 2 {
		t.Fatalf("expected one point per change, got %d: %+v", len(averaged), averaged)
	}
	if averaged[0].Price != 150 {
		t.Fatalf("expected 150 before the change, got %v", averaged[0].Price)
	}
	if averaged[1].Price != 200 {
		t.Fatalf("expected 200 after the change, got %v", averaged[1].Price)
	}
}

func TestAverageSeriesLeavesOutAShopThatDidNotSellItYet(t *testing.T) {
	// Counting a shop that had not listed the product as zero would drag the
	// average down and invent a price drop that never happened.
	series := []marketSeries{
		{shopID: "old", points: []PricePoint{{At: day(20), Price: 100}}},
		{shopID: "new", points: []PricePoint{{At: day(5), Price: 200}}},
	}

	averaged := averageSeries(series, marketNow, 30)

	if len(averaged) == 0 {
		t.Fatal("expected a line once both shops were listing")
	}
	for _, point := range averaged {
		// 50 is what averaging 100 with an absent shop read as zero would give.
		if point.Price == 50 {
			t.Fatalf("a shop that was not listing was counted as zero: %+v", point)
		}
	}
	if averaged[len(averaged)-1].Price != 150 {
		t.Fatalf("expected both to count once listed, got %v", averaged[len(averaged)-1].Price)
	}
}

func TestAverageSeriesStartsOnlyWhereThereIsAMarket(t *testing.T) {
	// Until a second shop lists the item there is nothing to compare against,
	// and averaging the one listing would hand this shop's own price back to
	// the reader labelled as the market's.
	series := []marketSeries{
		{shopID: "alone", points: []PricePoint{{At: day(20), Price: 100}}},
		{shopID: "later", points: []PricePoint{{At: day(5), Price: 200}}},
	}

	averaged := averageSeries(series, marketNow, 30)

	if len(averaged) == 0 {
		t.Fatal("expected a line once both shops were listing")
	}
	if averaged[0].At.Before(day(5)) {
		t.Fatalf("line began before a second shop listed, at %v", averaged[0].At)
	}
}

func TestAverageSeriesIsEmptyWhileOnlyOneShopSells(t *testing.T) {
	series := []marketSeries{
		{shopID: "alone", points: []PricePoint{{At: day(20), Price: 100}}},
	}

	if averaged := averageSeries(series, marketNow, 30); len(averaged) != 0 {
		t.Fatalf("expected no market line for a single seller, got %+v", averaged)
	}
}

func TestAverageSeriesCarriesAPriceSetBeforeTheWindow(t *testing.T) {
	// A shop that has not touched its price for months still charges it, so it
	// counts from the moment the comparison becomes possible.
	series := []marketSeries{
		{shopID: "a", points: []PricePoint{{At: day(200), Price: 100}}},
		{shopID: "b", points: []PricePoint{{At: day(5), Price: 200}}},
	}

	averaged := averageSeries(series, marketNow, 30)

	if len(averaged) == 0 {
		t.Fatal("expected a line to draw")
	}
	if !averaged[0].At.Equal(day(5)) {
		t.Fatalf("expected the line to start when the second shop listed, got %v", averaged[0].At)
	}
	if averaged[0].Price != 150 {
		t.Fatalf("expected the long-standing price to still count, got %v", averaged[0].Price)
	}
}

func TestPriceAt(t *testing.T) {
	points := []PricePoint{
		{At: day(20), Price: 100},
		{At: day(10), Price: 200},
	}

	if price, ok := priceAt(points, day(15)); !ok || price != 100 {
		t.Fatalf("expected the price still in effect, got %v ok=%v", price, ok)
	}
	if price, ok := priceAt(points, day(1)); !ok || price != 200 {
		t.Fatalf("expected the latest price, got %v ok=%v", price, ok)
	}
	if _, ok := priceAt(points, day(25)); ok {
		t.Fatal("a product that did not exist yet has no price")
	}
}

func TestSpreadReportsTheRangeNotJustTheAverage(t *testing.T) {
	// An average alone can hide one shop charging double.
	average, lowest, highest := spread([]domain.Product{
		{ShopID: "a", Price: 60000},
		{ShopID: "b", Price: 70000},
		{ShopID: "c", Price: 140000},
	})

	if average != 90000 {
		t.Fatalf("expected 90000, got %v", average)
	}
	if lowest != 60000 || highest != 140000 {
		t.Fatalf("expected the spread 60000..140000, got %v..%v", lowest, highest)
	}
}

func TestComparableNeedsMoreThanOneShop(t *testing.T) {
	// One shop selling something is not a market: an "average" line identical
	// to the shop's own price says nothing while looking like it says
	// something.
	if (MarketPrice{ShopCount: 1}).Comparable() {
		t.Fatal("one shop must not count as a comparison")
	}
	if !(MarketPrice{ShopCount: 2}).Comparable() {
		t.Fatal("two shops is a comparison")
	}
}

func TestMarketOffersFlagPricesAwayFromTheAverage(t *testing.T) {
	now := time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)
	products := []domain.Product{
		{ProductID: "p1", ShopID: "s1", Name: "Cà chua bi", Category: "rau", Price: 30000, Currency: "VND", Status: ProductStatusPublished},
		{ProductID: "p2", ShopID: "s2", Name: "Cà chua bi", Category: "rau", Price: 31000, Currency: "VND", Status: ProductStatusPublished},
		{ProductID: "p3", ShopID: "s3", Name: "Cà chua bi", Category: "rau", Price: 32000, Currency: "VND", Status: ProductStatusPublished},
		{ProductID: "p4", ShopID: "s4", Name: "Cà chua bi", Category: "rau", Price: 33000, Currency: "VND", Status: ProductStatusPublished},
		{ProductID: "p5", ShopID: "s5", Name: "Cà chua bi", Category: "rau", Price: 60000, Currency: "VND", Status: ProductStatusPublished},
		// Same name, different category: never averaged in.
		{ProductID: "p6", ShopID: "s6", Name: "Cà chua bi", Category: "hạt giống", Price: 5000, Currency: "VND", Status: ProductStatusPublished},
		// Draft, so not on sale and not part of the market.
		{ProductID: "p7", ShopID: "s7", Name: "Cà chua bi", Category: "rau", Price: 1000, Currency: "VND", Status: ProductStatusDraft},
	}

	service := NewService(&marketProductRepoStub{items: products}, nil, &marketShopRepoStub{
		names: map[string]string{"s1": "Vườn Đà Lạt", "s5": "Cửa hàng Xanh"},
	}, nil, nil)
	service.now = func() time.Time { return now }

	market, err := service.Market(context.Background(), products[0], 30)
	if err != nil {
		t.Fatalf("market: %v", err)
	}
	if market.ShopCount != 5 {
		t.Fatalf("shopCount = %d, want the five published rau listings", market.ShopCount)
	}
	if len(market.Offers) != 5 {
		t.Fatalf("offers = %d, want 5", len(market.Offers))
	}
	if market.Offers[0].Price != 30000 || market.Offers[4].Price != 60000 {
		t.Fatalf("offers are not cheapest first: %+v", market.Offers)
	}
	if market.Offers[0].ShopName != "Vườn Đà Lạt" {
		t.Fatalf("shopName = %q, want the name resolved", market.Offers[0].ShopName)
	}

	// Average is 37200; 60000 is 61.3% over it, past the 20% default, while
	// the cheapest of the cluster is only 19.4% under and stays unflagged.
	if !market.Offers[4].Flagged {
		t.Errorf("the outlier at %v was not flagged", market.Offers[4].Price)
	}
	for _, offer := range market.Offers[:4] {
		if offer.Flagged {
			t.Errorf("an ordinary price was flagged: %+v", offer)
		}
	}
	if market.AlertPercent != domain.DefaultPriceAlertPercent {
		t.Errorf("alertPercent = %v, want the default echoed back", market.AlertPercent)
	}
}

type marketProductRepoStub struct{ items []domain.Product }

func (r *marketProductRepoStub) Save(context.Context, domain.Product) error { return nil }
func (r *marketProductRepoStub) GetByID(_ context.Context, productID string) (domain.Product, error) {
	for _, item := range r.items {
		if item.ProductID == productID {
			return item, nil
		}
	}
	return domain.Product{}, nil
}
func (r *marketProductRepoStub) List(context.Context, repository.ProductListFilter) ([]domain.Product, error) {
	return r.items, nil
}

type marketShopRepoStub struct{ names map[string]string }

func (r *marketShopRepoStub) Save(context.Context, domain.Shop) error { return nil }
func (r *marketShopRepoStub) GetByID(_ context.Context, shopID string) (domain.Shop, error) {
	return domain.Shop{ShopID: shopID, Name: r.names[shopID]}, nil
}
func (r *marketShopRepoStub) List(context.Context, repository.ShopListFilter) ([]domain.Shop, error) {
	return nil, nil
}
