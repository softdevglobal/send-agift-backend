package routes

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"myapp/internal/handlers"
	"myapp/internal/middleware"
)

// RegisterModerationRoutes mounts reporting and blocking for signed-in
// customers and sellers, and the report queue for admins.
//
//	POST   /reports                      . Report content (reason + optional details)
//	GET    /blocks                       . People I blocked
//	POST   /blocks                       . Block whoever posted this content
//	DELETE /blocks/{id}                  . Unblock
//
//	GET    /admin/reports                . Queue (?status=open|actioned|dismissed|all)
//	GET    /admin/reports/{id}           . One report with the content as it is now
//	POST   /admin/reports/{id}/resolve   . Remove or keep, optionally suspend the author
//	PATCH  /admin/customers/{id}/status  . Suspend a customer or let them back in
func RegisterModerationRoutes(r chi.Router, moderation *handlers.ModerationHandler, jwtSecret string, sellerActive func(http.Handler) http.Handler) {
	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireAuth(jwtSecret))
		r.Use(middleware.RequireRole("customer", "seller"))
		r.Use(sellerActive)

		r.With(middleware.RateLimitByUser(30, time.Hour)).Post("/reports", moderation.Report)
		r.Get("/blocks", moderation.ListBlocks)
		r.With(middleware.RateLimitByUser(60, time.Hour)).Post("/blocks", moderation.Block)
		r.Delete("/blocks/{id}", moderation.Unblock)
	})

	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireAuth(jwtSecret))
		r.Use(middleware.RequireRole("admin"))

		r.Get("/admin/reports", moderation.AdminListReports)
		r.Get("/admin/reports/{id}", moderation.AdminGetReport)
		r.Post("/admin/reports/{id}/resolve", moderation.AdminResolveReport)
		r.Patch("/admin/customers/{id}/status", moderation.AdminSetCustomerStatus)
	})
}
