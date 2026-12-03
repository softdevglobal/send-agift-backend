package services

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"myapp/internal/models"
	"myapp/internal/repository"
)

var (
	ErrInvalidCustomerType = errors.New("invalid customer_type")
)

// MarketplaceService exposes read-only, customer-facing marketplace browsing.
// It is public (no JWT required).
type MarketplaceService struct {
	sellers  *repository.SellerRepository
	products *repository.ProductRepository
	blocks   BlockedSellerLookup
}

// BlockedSellerLookup lists the sellers a customer blocked.
type BlockedSellerLookup interface {
	BlockedSellers(ctx context.Context, customerID string) (map[uuid.UUID]bool, error)
}

// UseBlocks leaves blocked sellers' shops out of a customer's shop list, which
// is where the app's whole catalog comes from.
func (s *MarketplaceService) UseBlocks(b BlockedSellerLookup) { s.blocks = b }

func NewMarketplaceService(
	sellers *repository.SellerRepository,
	products *repository.ProductRepository,
) *MarketplaceService {
	return &MarketplaceService{
		sellers:  sellers,
		products: products,
	}
}

// ListActiveShops lists active shops. viewerCustomerID, when set, leaves out
// shops of sellers that customer blocked.
func (s *MarketplaceService) ListActiveShops(ctx context.Context, viewerCustomerID string) ([]models.Shop, error) {
	shops, err := s.sellers.ListActiveShops(ctx)
	if err != nil || viewerCustomerID == "" || s.blocks == nil {
		return shops, err
	}
	blocked, err := s.blocks.BlockedSellers(ctx, viewerCustomerID)
	if err != nil || len(blocked) == 0 {
		return shops, err
	}
	kept := make([]models.Shop, 0, len(shops))
	for _, shop := range shops {
		if !blocked[shop.SellerID] {
			kept = append(kept, shop)
		}
	}
	return kept, nil
}

// GetActiveShop returns one active shop for a public shop page.
func (s *MarketplaceService) GetActiveShop(ctx context.Context, shopID string) (*models.Shop, error) {
	shop, err := s.sellers.GetActiveShopByID(ctx, shopID)
	if err != nil {
		if errors.Is(err, repository.ErrShopNotFound) {
			return nil, ErrShopNotFound
		}
		return nil, err
	}
	return shop, nil
}

func (s *MarketplaceService) ListPublishedProductsByShop(ctx context.Context, shopID, customerType string) ([]models.Product, error) {
	customerType, err := normalizeCustomerType(customerType)
	if err != nil {
		return nil, err
	}
	return s.products.ListPublishedByShopForCustomerType(ctx, shopID, customerType)
}

// GetPublishedProduct returns one published product plus its shop, for a public product page.
func (s *MarketplaceService) GetPublishedProduct(ctx context.Context, productID, customerType string) (*models.PublicProduct, error) {
	customerType, err := normalizeCustomerType(customerType)
	if err != nil {
		return nil, err
	}
	product, err := s.products.GetPublishedByIDForCustomerType(ctx, productID, customerType)
	if err != nil {
		if errors.Is(err, repository.ErrProductNotFound) {
			return nil, ErrProductNotFound
		}
		return nil, err
	}
	return product, nil
}

// normalizeCustomerType defaults the audience filter to 'personal'.
func normalizeCustomerType(customerType string) (string, error) {
	customerType = strings.TrimSpace(strings.ToLower(customerType))
	if customerType == "" {
		return "personal", nil
	}
	if customerType != "personal" && customerType != "corporate" {
		return "", ErrInvalidCustomerType
	}
	return customerType, nil
}
