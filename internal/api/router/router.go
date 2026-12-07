package router

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"vngrocery/internal/api/handler"
	"vngrocery/internal/api/middleware"
	cachepkg "vngrocery/pkg/cache"
)

type Dependencies struct {
	HealthHandler             *handler.HealthHandler
	DocsHandler               *handler.DocsHandler
	AuthHandler               *handler.AuthHandler
	AdminUserHandler          *handler.AdminUserHandler
	SettingsHandler           *handler.SettingsHandler
	AdminStatsHandler         *handler.AdminStatsHandler
	BlockscanHandler          *handler.BlockscanHandler
	EventLogHandler           *handler.EventLogHandler
	MediaHandler              *handler.MediaHandler
	ProductHandler            *handler.ProductHandler
	SellerHandler             *handler.SellerHandler
	BuyerHandler              *handler.BuyerHandler
	ShopHandler               *handler.ShopHandler
	CommentHandler            *handler.CommentHandler
	VoucherHandler            *handler.VoucherHandler
	RecommendationHandler     *handler.RecommendationHandler
	EngagementHandler         *handler.EngagementHandler
	NotificationHandler       *handler.NotificationHandler
	AuthMiddleware            *middleware.AuthRequired
	AdminMiddleware           *middleware.AdminRequired
	SellerMiddleware          *middleware.SellerRequired
	Metrics                   *middleware.Metrics
	RateLimitStore            middleware.RateLimitStore
	RateLimitMaxRequests      int
	RateLimitWindow           time.Duration
	AdminRateLimitMaxRequests int
	AdminRateLimitWindow      time.Duration
}

func New(deps Dependencies) *gin.Engine {
	engine := gin.New()
	metrics := deps.Metrics
	if metrics == nil {
		metrics = middleware.NewMetrics()
	}
	// No floor under maxRequests: 0 is how a deployment switches the limiter
	// off, and RateLimitWithStore already lets everything through at 0.
	// No floor under maxRequests: 0 is how a deployment switches the limiter
	// off, and RateLimitWithStore already lets everything through at 0.
	maxRequests := deps.RateLimitMaxRequests
	window := deps.RateLimitWindow
	if window <= 0 {
		window = time.Minute
	}
	adminMaxRequests := deps.AdminRateLimitMaxRequests
	adminWindow := deps.AdminRateLimitWindow
	if adminWindow <= 0 {
		adminWindow = time.Minute
	}
	globalRateLimit := middleware.RateLimitWithKeyPrefix(deps.RateLimitStore, "global:", maxRequests, window, metrics)
	adminRateLimit := middleware.RateLimitWithKeyPrefix(deps.RateLimitStore, "admin:", adminMaxRequests, adminWindow, metrics)
	engine.Use(gin.Recovery(), middleware.StructuredLogger(metrics), func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Origin, X-Requested-With")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Writer.Header().Set("Access-Control-Allow-Credentials", "false")
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}
		if cachepkg.ParseRealtimeFlag(c.Query("realtime")) {
			c.Request = c.Request.WithContext(cachepkg.WithBypass(c.Request.Context(), true))
			c.Header("Cache-Control", "no-store")
		}
		c.Next()
	}, func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/v1/admin/") {
			adminRateLimit(c)
			return
		}
		globalRateLimit(c)
	})
	optionalAuth := func(c *gin.Context) { c.Next() }
	if deps.AuthMiddleware != nil {
		optionalAuth = deps.AuthMiddleware.Optional()
	}
	sellerOnly := func(c *gin.Context) { c.Next() }
	if deps.SellerMiddleware != nil {
		sellerOnly = deps.SellerMiddleware.Handle()
	}

	engine.GET("/health", deps.HealthHandler.Health)
	engine.GET("/metrics", metrics.Handler())
	engine.GET("/docs", deps.DocsHandler.SwaggerUI)
	engine.GET("/openapi.json", deps.DocsHandler.OpenAPI)

	v1 := engine.Group("/v1")
	{
		v1.GET("/health", deps.HealthHandler.Health)
		v1.POST("/auth/register", deps.AuthHandler.Register)
		v1.POST("/auth/login", deps.AuthHandler.Login)
		v1.POST("/admin/auth/login", deps.AuthHandler.AdminLogin)
		v1.POST("/auth/google", deps.AuthHandler.GoogleLogin)
		v1.POST("/auth/refresh", deps.AuthHandler.Refresh)
		v1.POST("/auth/logout", deps.AuthHandler.Logout)
		v1.POST("/auth/password/forgot", deps.AuthHandler.ForgotPassword)
		v1.POST("/auth/password/reset", deps.AuthHandler.ResetPassword)
		v1.DELETE("/me", deps.AuthMiddleware.Handle(), deps.AuthHandler.DeleteMe)
		v1.GET("/events", deps.AuthMiddleware.Handle(), deps.EventLogHandler.List)
		v1.GET("/events/verify", deps.AuthMiddleware.Handle(), deps.EventLogHandler.VerifyResource)
		v1.GET("/events/:eventId/verify", deps.AuthMiddleware.Handle(), deps.EventLogHandler.VerifyEvent)
		v1.GET("/shops", deps.ShopHandler.List)
		v1.GET("/shops/:shopId", deps.ShopHandler.GetByID)
		// Unauthenticated: this is what the QR on a printed crate label
		// resolves to, and a shopper holding the crate has no account.
		v1.GET("/bundles/:bundleId", deps.ShopHandler.GetPledgeByBundle)
		v1.GET("/shops/:shopId/pledges", deps.ShopHandler.ListPledges)
		v1.GET("/shops/:shopId/pledges/:pledgeId/integrity", deps.ShopHandler.GetPledgeIntegrity)
		v1.GET("/shops/:shopId/pledges/:pledgeId/proof", deps.ShopHandler.GetPledgeProof)
		v1.GET("/shops/:shopId/products", deps.ProductHandler.List)
		v1.GET("/shops/:shopId/products/:productId", deps.ProductHandler.GetByID)
		v1.GET("/shops/:shopId/products/:productId/freshness-reports", deps.ProductHandler.ListFreshnessReports)
		v1.GET("/shops/:shopId/products/:productId/history", deps.ProductHandler.History)
		v1.GET("/shops/:shopId/products/:productId/market", deps.ProductHandler.Market)
		v1.GET("/shops/:shopId/reviews", deps.ShopHandler.ListReviews)
		if deps.VoucherHandler != nil {
			v1.GET("/vouchers/:voucherId", deps.VoucherHandler.Get)
			v1.POST("/vouchers/check", deps.VoucherHandler.Check)
			v1.GET("/shops/:shopId/vouchers", deps.VoucherHandler.ListShop)
			v1.GET("/vouchers", deps.VoucherHandler.ListFeatured)
		}
		v1.GET("/me", deps.AuthMiddleware.Handle(), deps.AuthHandler.Me)
		v1.GET("/me/shop", deps.AuthMiddleware.Handle(), deps.ShopHandler.GetMine)
		v1.PATCH("/me", deps.AuthMiddleware.Handle(), deps.AuthHandler.UpdateMe)
		v1.POST("/me/password", deps.AuthMiddleware.Handle(), deps.AuthHandler.ChangePassword)
		v1.POST("/me/become-seller", deps.AuthMiddleware.Handle(), deps.AuthHandler.BecomeSeller)
		v1.POST("/shops", deps.AuthMiddleware.Handle(), sellerOnly, deps.ShopHandler.Create)
		v1.POST("/shops/:shopId/products", deps.AuthMiddleware.Handle(), sellerOnly, deps.ProductHandler.Create)
		v1.GET("/seller/shops/:shopId/products", deps.AuthMiddleware.Handle(), sellerOnly, deps.ProductHandler.ListSeller)
		v1.POST("/shops/:shopId/products/bulk", deps.AuthMiddleware.Handle(), sellerOnly, deps.ProductHandler.BulkUpsert)
		v1.POST("/shops/:shopId/products/:productId/freshness-reports", deps.AuthMiddleware.Handle(), deps.ProductHandler.CreateFreshnessReport)
		v1.PUT("/shops/:shopId", deps.AuthMiddleware.Handle(), sellerOnly, deps.ShopHandler.Update)
		v1.PUT("/shops/:shopId/products/:productId", deps.AuthMiddleware.Handle(), sellerOnly, deps.ProductHandler.Update)
		v1.DELETE("/shops/:shopId", deps.AuthMiddleware.Handle(), sellerOnly, deps.ShopHandler.Delete)
		v1.DELETE("/shops/:shopId/products/:productId", deps.AuthMiddleware.Handle(), sellerOnly, deps.ProductHandler.Delete)
		if deps.CommentHandler != nil {
			// Public read with optional auth: guests read approved comments;
			// signed-in callers also learn CanComment and see their own pending
			// comments.
			v1.GET("/shops/:shopId/products/:productId/comments", optionalAuth, deps.CommentHandler.List)
			v1.POST("/shops/:shopId/products/:productId/comments", deps.AuthMiddleware.Handle(), deps.CommentHandler.Create)
			v1.GET("/seller/shops/:shopId/comments", deps.AuthMiddleware.Handle(), sellerOnly, deps.CommentHandler.ListForShop)
			v1.POST("/shops/:shopId/comments/:commentId/moderation", deps.AuthMiddleware.Handle(), sellerOnly, deps.CommentHandler.Moderate)
			v1.POST("/shops/:shopId/comments/:commentId/reply", deps.AuthMiddleware.Handle(), sellerOnly, deps.CommentHandler.Reply)
			v1.DELETE("/shops/:shopId/comments/:commentId", deps.AuthMiddleware.Handle(), deps.CommentHandler.Delete)
		}
		if deps.EngagementHandler != nil {
			// Public read with optional auth: guests see totals; signed-in
			// callers also see which marks belong to them.
			v1.GET("/engagements", optionalAuth, deps.EngagementHandler.Get)
			v1.POST("/engagements", deps.AuthMiddleware.Handle(), deps.EngagementHandler.Toggle)
		}
		v1.POST("/shops/:shopId/reviews", deps.AuthMiddleware.Handle(), deps.ShopHandler.CreateReview)
		v1.DELETE("/shops/:shopId/reviews/me", deps.AuthMiddleware.Handle(), deps.ShopHandler.DeleteReview)
		if deps.NotificationHandler != nil {
			v1.GET("/me/notifications", deps.AuthMiddleware.Handle(), deps.NotificationHandler.List)
			v1.POST("/me/notifications/read-all", deps.AuthMiddleware.Handle(), deps.NotificationHandler.MarkAllRead)
			v1.POST("/me/notifications/:notificationId/read", deps.AuthMiddleware.Handle(), deps.NotificationHandler.MarkRead)
		}
		if deps.VoucherHandler != nil {
			v1.POST("/shops/:shopId/vouchers", deps.AuthMiddleware.Handle(), sellerOnly, deps.VoucherHandler.Create)
			v1.GET("/me/vouchers", deps.AuthMiddleware.Handle(), deps.VoucherHandler.Wallet)
			v1.POST("/me/vouchers", deps.AuthMiddleware.Handle(), deps.VoucherHandler.Save)
			v1.POST("/me/vouchers/manual", deps.AuthMiddleware.Handle(), deps.VoucherHandler.AddManual)
			v1.POST("/me/vouchers/:userVoucherId/use", deps.AuthMiddleware.Handle(), deps.VoucherHandler.Use)
		}
		if deps.RecommendationHandler != nil {
			v1.GET("/me/recommendations", optionalAuth, deps.RecommendationHandler.List)
			v1.GET("/recommendations", optionalAuth, deps.RecommendationHandler.List)
		}
		if deps.BuyerHandler != nil {
			v1.GET("/me/checks", deps.AuthMiddleware.Handle(), deps.BuyerHandler.ListMine)
		}
		v1.GET("/admin/shops", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ShopHandler.AdminList)
		v1.GET("/admin/shops/:shopId", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ShopHandler.AdminGetByID)
		v1.PATCH("/admin/shops/:shopId/moderation", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ShopHandler.Moderate)
		v1.POST("/admin/shops/:shopId/pledges/:pledgeId/reanchor", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ShopHandler.ReanchorPledgeIntegrity)
		v1.POST("/admin/shops/:shopId/pledges/:pledgeId/revoke", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ShopHandler.RevokePledgeIntegrity)
		v1.PATCH("/admin/products/:productId/moderation", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ProductHandler.Moderate)
		v1.GET("/admin/certifications", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ProductHandler.ListCertifications)
		v1.PATCH("/admin/products/:productId/certifications/:certId", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ProductHandler.ReviewCertification)
		v1.PATCH("/admin/product-freshness-reports/:reportId/moderation", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ProductHandler.ModerateFreshnessReport)
		v1.PATCH("/admin/buyer-checks/:checkId/moderation", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.BuyerHandler.Moderate)
		v1.GET("/admin/buyer-checks", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.BuyerHandler.ListAdmin)
		v1.GET("/admin/product-freshness-reports", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.ProductHandler.ListFreshnessReportsAdmin)
		v1.GET("/admin/stats", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.AdminStatsHandler.Get)
		if deps.BlockscanHandler != nil {
			v1.GET("/admin/blockscan/overview", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.BlockscanHandler.Overview)
			v1.GET("/admin/blockscan/blocks/:ref", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.BlockscanHandler.GetBlock)
			v1.GET("/admin/blockscan/tx/:txHash", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.BlockscanHandler.GetTransaction)
			v1.GET("/admin/blockscan/records/:recordId", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.BlockscanHandler.LookupRecord)
			v1.GET("/admin/blockscan/search", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.BlockscanHandler.Search)
		}
		v1.GET("/admin/settings", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.SettingsHandler.Get)
		v1.PUT("/admin/settings", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.SettingsHandler.Update)
		v1.GET("/admin/users", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.AdminUserHandler.List)
		v1.PATCH("/admin/users/:userId/role", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.AdminUserHandler.UpdateRole)
		v1.PATCH("/admin/users/:userId/status", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.AdminUserHandler.UpdateStatus)
		v1.POST("/admin/users/:userId/keys/rotate", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.AdminUserHandler.RotateAccountKey)
		v1.POST("/admin/users/:userId/keys/recover", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.AdminUserHandler.RecoverAccountKey)
		v1.POST("/admin/users/:userId/keys/backfill", deps.AuthMiddleware.Handle(), deps.AdminMiddleware.Handle(), deps.AdminUserHandler.BackfillAccountKey)
		v1.POST("/seller/score", deps.AuthMiddleware.Handle(), sellerOnly, deps.SellerHandler.Score)
		v1.POST("/seller/commit", deps.AuthMiddleware.Handle(), sellerOnly, deps.SellerHandler.Commit)
		v1.POST("/shops/:shopId/pledges/:pledgeId/bundle-token", deps.AuthMiddleware.Handle(), sellerOnly, deps.SellerHandler.ReissueBundleToken)
		v1.POST("/buyer/check", deps.AuthMiddleware.Handle(), deps.BuyerHandler.Check)
		if deps.MediaHandler != nil {
			v1.GET("/media/ipfs/:cid", deps.MediaHandler.ServeIPFS)
			v1.POST("/media/images", deps.AuthMiddleware.Handle(), deps.MediaHandler.UploadImage)
			v1.POST("/media/clips", deps.AuthMiddleware.Handle(), sellerOnly, deps.MediaHandler.UploadClip)
		}
	}

	return engine
}
