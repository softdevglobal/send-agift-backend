package routes

import (
	"github.com/go-chi/chi/v5"

	"myapp/internal/handlers"
	"myapp/internal/middleware"
)

// RegisterMarketplaceRoutes mounts customer-facing, read-only marketplace browsing routes.
// These endpoints are public (no JWT required) and only ever expose active shops
// and published products.
//
//	GET /shops                      . All active shops
//	GET /shops/{shopId}             . One shop (storefront header)
//	GET /shops/{shopId}/products    . That shop's published products
//	GET /products/{productId}       . One product + its shop (product page)
//
// The matching reel feeds (/shops/{shopId}/reels, /products/{productId}/reels)
// are registered in RegisterReelRoutes.
//
// A signed-in customer's token is read when present, so shops of sellers
// they blocked are left out of /shops.
func RegisterMarketplaceRoutes(r chi.Router, shops *handlers.ShopsHandler, jwtSecret string) {
	r.With(middleware.OptionalCustomerOrGuest(jwtSecret, false)).Get("/shops", shops.ListActiveShops)
	r.Get("/shops/{shopId}", shops.GetShop)
	r.Get("/shops/{shopId}/products", shops.ListShopProducts)
	r.Get("/products/{productId}", shops.GetProduct)
}
