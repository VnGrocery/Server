package cache

import (
	"context"
	"log"

	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	cachepkg "vngrocery/pkg/cache"
)

const productNamespace = "products"

type ProductRepository struct {
	base  repository.ProductRepository
	cache *cachepkg.Store
}

func NewProductRepository(base repository.ProductRepository, cache *cachepkg.Store) *ProductRepository {
	return &ProductRepository{base: base, cache: cache}
}

func (r *ProductRepository) Save(ctx context.Context, product domain.Product) error {
	if err := r.base.Save(ctx, product); err != nil {
		return err
	}
	if !r.cacheEnabled() {
		return nil
	}
	if err := r.cache.BumpVersion(ctx, productNamespace); err != nil {
		log.Printf("[warn] cache bump failed for %s (fail-open): %v", productNamespace, err)
	}
	return nil
}

func (r *ProductRepository) GetByID(ctx context.Context, productID string) (domain.Product, error) {
	if cachepkg.ShouldBypass(ctx) || !r.cacheEnabled() {
		return r.base.GetByID(ctx, productID)
	}
	version, key, err := r.keyWithVersion(ctx, "id:"+productID)
	if err == nil {
		var cached domain.Product
		if hit, getErr := r.cache.GetJSON(ctx, key, &cached); getErr == nil && hit {
			return cached, nil
		}
	}

	item, err := r.base.GetByID(ctx, productID)
	if err != nil {
		return domain.Product{}, err
	}
	if key != "" {
		_ = r.cache.SetJSON(ctx, r.cache.BuildKey(productNamespace, version, "id:"+productID), item)
	}
	return item, nil
}

func (r *ProductRepository) List(ctx context.Context, filter repository.ProductListFilter) ([]domain.Product, error) {
	if cachepkg.ShouldBypass(ctx) || !r.cacheEnabled() {
		return r.base.List(ctx, filter)
	}
	suffix, err := buildSuffix(filter)
	if err != nil {
		return r.base.List(ctx, filter)
	}
	version, key, err := r.keyWithVersion(ctx, "list:"+suffix)
	if err == nil {
		var cached []domain.Product
		if hit, getErr := r.cache.GetJSON(ctx, key, &cached); getErr == nil && hit {
			return cached, nil
		}
	}

	items, err := r.base.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	if key != "" {
		_ = r.cache.SetJSON(ctx, r.cache.BuildKey(productNamespace, version, "list:"+suffix), items)
	}
	return items, nil
}

func (r *ProductRepository) keyWithVersion(ctx context.Context, suffix string) (int64, string, error) {
	if !r.cacheEnabled() {
		return 0, "", nil
	}
	version, err := r.cache.Version(ctx, productNamespace)
	if err != nil {
		return 0, "", err
	}
	return version, r.cache.BuildKey(productNamespace, version, suffix), nil
}

func (r *ProductRepository) cacheEnabled() bool {
	return r.cache != nil && r.cache.IsEnabled()
}
