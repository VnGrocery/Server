package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vngrocery/internal/api/handler"
	"vngrocery/internal/api/middleware"
	"vngrocery/internal/api/router"
	"vngrocery/internal/domain"
	"vngrocery/internal/repository"
	cacherepo "vngrocery/internal/repository/cache"
	mongorepo "vngrocery/internal/repository/mongo"
	adminstatsservice "vngrocery/internal/service/adminstats"
	auditservice "vngrocery/internal/service/audit"
	authservice "vngrocery/internal/service/auth"
	blockscanservice "vngrocery/internal/service/blockscan"
	bundletokenservice "vngrocery/internal/service/bundletoken"
	buyerservice "vngrocery/internal/service/buyer"
	commentservice "vngrocery/internal/service/comment"
	engagementservice "vngrocery/internal/service/engagement"
	integrityservice "vngrocery/internal/service/integrity"
	notificationservice "vngrocery/internal/service/notification"
	productservice "vngrocery/internal/service/product"
	recommendservice "vngrocery/internal/service/recommend"
	sellerservice "vngrocery/internal/service/seller"
	settingsservice "vngrocery/internal/service/settings"
	shopservice "vngrocery/internal/service/shop"
	useradminservice "vngrocery/internal/service/useradmin"
	visionservice "vngrocery/internal/service/vision"
	voucherservice "vngrocery/internal/service/voucher"
	alertpkg "vngrocery/pkg/alert"
	besupkg "vngrocery/pkg/besu"
	cachepkg "vngrocery/pkg/cache"
	"vngrocery/pkg/config"
	ipfspkg "vngrocery/pkg/ipfs"
	mongopkg "vngrocery/pkg/mongodb"
	vaultpkg "vngrocery/pkg/vault"
)

type vaultAccountKeyStore struct {
	client *vaultpkg.Client
}

func (s vaultAccountKeyStore) CreateAccountKey(ctx context.Context, userID string) (authservice.AccountKey, error) {
	key, err := s.client.CreateAccountKey(ctx, userID)
	if err != nil {
		return authservice.AccountKey{}, err
	}

	return authservice.AccountKey{
		PublicKey:  key.PublicKey,
		Algorithm:  key.Algorithm,
		VaultPath:  key.VaultPath,
		PrivateKey: key.PrivateKey,
	}, nil
}

func (s vaultAccountKeyStore) DeleteAccountKey(ctx context.Context, vaultPath string) error {
	return s.client.DeleteAccountKey(ctx, vaultPath)
}

func main() {
	appCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}
	if err := cfg.ValidateVision(); err != nil {
		log.Fatalf("failed to validate vision config: %v", err)
	}

	jwtService := authservice.NewJWTService(cfg.JWTSecret, "vngrocery")
	// Freshness AI runs exclusively on Mobile via bundled ONNX; the server never
	// invokes OpenAI or any server-side vision scorer.
	var visionScorer visionservice.ImageScorer
	log.Printf("server AI vision is disabled (on-device ONNX scoring only)")
	var rateLimitStore middleware.RateLimitStore
	var pledgeRepository repository.PledgeRepository
	var buyerCheckRepository repository.BuyerCheckRepository
	var productRepository repository.ProductRepository
	var productFreshnessReportRepository repository.ProductFreshnessReportRepository
	var shopRepository repository.ShopRepository
	var shopReviewRepository repository.ShopReviewRepository
	var productCommentRepository repository.ProductCommentRepository
	var voucherRepository repository.VoucherRepository
	var engagementRepository repository.EngagementRepository
	var userVoucherRepository repository.UserVoucherRepository
	var userRepository repository.UserRepository
	var authUserRepository repository.AuthUserRepository
	var refreshTokenRepository repository.RefreshTokenRepository
	var passwordResetTokenRepository repository.PasswordResetTokenRepository
	var bundleTokenUseRepository repository.BundleTokenUseRepository
	var eventLogRepository repository.EventLogRepository
	var mongoApp *mongopkg.App
	var cacheStore *cachepkg.Store
	if cfg.CacheBackend == "redis" {
		redisDB, err := strconv.Atoi(cfg.RedisDB)
		if err != nil || redisDB < 0 {
			log.Fatalf("invalid REDIS_DB: %q", cfg.RedisDB)
		}
		redisKV := cachepkg.NewRedisKV(cfg.RedisAddr, cfg.RedisPassword, redisDB)
		pingCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := redisKV.Ping(pingCtx); err != nil {
			log.Fatalf("failed to connect redis cache: %v", err)
		}
		defer func() {
			if closeErr := redisKV.Close(); closeErr != nil {
				log.Printf("failed to close Redis resources: %v", closeErr)
			}
		}()
		cacheStore = cachepkg.NewStore(redisKV, cfg.CachePrefix, time.Duration(mustParseInt(cfg.CacheTTLSeconds, 30))*time.Second)
	}

	// MongoDB is the only supported backend; the Firestore repositories were
	// removed from this repository.
	if !cfg.UseMongo() {
		log.Fatalf("MONGODB_ENABLED must be true: MongoDB is the only supported storage backend")
	}
	mongoApp, err = mongopkg.NewApp(cfg)
	if err != nil {
		log.Fatalf("failed to initialize MongoDB: %v", err)
	}
	mongorepo.EnsureIndexes(appCtx, mongoApp.Database)
	defer func() {
		if closeErr := mongoApp.Close(); closeErr != nil {
			log.Printf("failed to close MongoDB resources: %v", closeErr)
		}
	}()

	pledgeRepository = mongorepo.NewPledgeRepository(mongoApp.Database)
	buyerCheckRepository = mongorepo.NewBuyerCheckRepository(mongoApp.Database)
	productRepository = mongorepo.NewProductRepository(mongoApp.Database)
	productFreshnessReportRepository = mongorepo.NewProductFreshnessReportRepository(mongoApp.Database)
	shopRepository = mongorepo.NewShopRepository(mongoApp.Database)
	shopReviewRepository = mongorepo.NewShopReviewRepository(mongoApp.Database)
	productCommentRepository = mongorepo.NewProductCommentRepository(mongoApp.Database)
	voucherRepository = mongorepo.NewVoucherRepository(mongoApp.Database)
	engagementRepository = mongorepo.NewEngagementRepository(mongoApp.Database)
	userVoucherRepository = mongorepo.NewUserVoucherRepository(mongoApp.Database)
	userRepository = mongorepo.NewUserRepository(mongoApp.Database)
	authUserRepository = mongorepo.NewAuthUserRepository(mongoApp.Database)
	refreshTokenRepository = mongorepo.NewRefreshTokenRepository(mongoApp.Database)
	passwordResetTokenRepository = mongorepo.NewPasswordResetTokenRepository(mongoApp.Database)
	bundleTokenUseRepository = mongorepo.NewBundleTokenUseRepository(mongoApp.Database)
	eventLogRepository = mongorepo.NewEventLogRepository(mongoApp.Database)
	settingsRepository := mongorepo.NewSettingsRepository(mongoApp.Database)
	notificationRepository := mongorepo.NewNotificationRepository(mongoApp.Database)
	rateLimitStore = middleware.NewMemoryRateLimitStore()
	if cfg.RateLimitBackend == "firestore" {
		log.Printf("RATE_LIMIT_BACKEND=firestore ignored because MongoDB is active; using memory rate limit store")
	}
	if cacheStore != nil && cacheStore.IsEnabled() {
		shopRepository = cacherepo.NewShopRepository(shopRepository, cacheStore)
		productRepository = cacherepo.NewProductRepository(productRepository, cacheStore)
		eventLogRepository = cacherepo.NewEventLogRepository(eventLogRepository, cacheStore)
		log.Printf("cache enabled: backend=%s ttl=%ss prefix=%s", cfg.CacheBackend, cfg.CacheTTLSeconds, cfg.CachePrefix)
	}
	metrics := middleware.NewMetrics()
	var accountKeys authservice.AccountKeyStore
	var auditSigner auditservice.Signer
	var integrityManager *integrityservice.Service
	var ipfsClient *ipfspkg.Client
	if cfg.IPFSEnabled {
		ipfsClient = ipfspkg.NewClient(cfg.IPFSAPIURL, cfg.IPFSGatewayURL)
	}
	if cfg.VaultEnabled {
		vaultClient := vaultpkg.NewClient(vaultpkg.Config{
			Address:        cfg.VaultAddr,
			Token:          cfg.VaultToken,
			KVMount:        cfg.VaultKVMount,
			KeysPathPrefix: cfg.VaultKeysPathPrefix,
		})
		accountKeys = vaultAccountKeyStore{client: vaultClient}
		auditSigner = vaultClient
	}
	auditQueryService := auditservice.NewService(eventLogRepository, authUserRepository, auditSigner)
	var auditLogger *auditservice.Service
	if auditSigner != nil {
		auditLogger = auditQueryService
	}
	alertNotifier := alertpkg.NewMultiNotifier(
		alertpkg.NewWebhookClient(cfg.AlertWebhookURL, time.Duration(mustParseInt(cfg.AlertTimeoutSec, 5))*time.Second),
		alertpkg.NewSlackClient(cfg.AlertSlackWebhookURL, time.Duration(mustParseInt(cfg.AlertTimeoutSec, 5))*time.Second),
		alertpkg.NewTelegramClient(cfg.AlertTelegramBotToken, cfg.AlertTelegramChatID, time.Duration(mustParseInt(cfg.AlertTimeoutSec, 5))*time.Second),
		alertpkg.NewSMTPClient(cfg.AlertSMTPHost, cfg.AlertSMTPPort, cfg.AlertSMTPUsername, cfg.AlertSMTPPassword, cfg.AlertSMTPFrom, cfg.AlertSMTPTo),
	)
	integrityManager = integrityservice.NewService(pledgeRepository, nil, auditLogger)
	integrityManager.SetShopRepository(shopRepository)
	integrityManager.SetFreshnessReportRepository(productFreshnessReportRepository)
	integrityManager.SetNotifier(alertAdapter{client: alertNotifier})
	integrityManager.SetObserver(metrics)
	var besuClient *besupkg.Client
	if cfg.BesuEnabled {
		besuClient = besupkg.NewClient(besupkg.Config{
			RPCURL:          cfg.BesuRPCURL,
			RPCURLs:         splitCommaSeparated(cfg.BesuRPCURLs),
			ContractAddress: cfg.BesuContractAddress,
			FromAddress:     cfg.BesuFromAddress,
			PrivateKey:      cfg.BesuPrivateKey,
			ChainID:         cfg.BesuChainID,
			GasLimit:        mustParseUint(cfg.BesuGasLimit, 250000),
			ReceiptTimeout:  time.Duration(mustParseInt(cfg.BesuReceiptTimeoutSec, 30)) * time.Second,
		})
		integrityManager = integrityservice.NewService(pledgeRepository, besuClientAdapter{client: besuClient}, auditLogger)
		integrityManager.SetShopRepository(shopRepository)
		integrityManager.SetFreshnessReportRepository(productFreshnessReportRepository)
		integrityManager.SetNotifier(alertAdapter{client: alertNotifier})
		integrityManager.SetObserver(metrics)
		if cfg.BesuWorkerEnabled {
			integrityManager.StartBackground(appCtx, integrityservice.WorkerConfig{
				PendingInterval: time.Duration(mustParseInt(cfg.BesuPendingIntervalSec, 3)) * time.Second,
				VerifyInterval:  time.Duration(mustParseInt(cfg.BesuVerifyIntervalSec, 8)) * time.Second,
				PendingBatch:    mustParseInt(cfg.BesuPendingBatchSize, 25),
				VerifyBatch:     mustParseInt(cfg.BesuVerifyBatchSize, 50),
			})
		}
	}
	accountService := authservice.NewAccountService(
		authUserRepository,
		userRepository,
		refreshTokenRepository,
		passwordResetTokenRepository,
		accountKeys,
		auditLogger,
		nil,
		jwtService,
		24*time.Hour,
		30*24*time.Hour,
		cfg.GoogleClientID,
		splitCommaSeparated(cfg.BootstrapAdminEmails)...,
	)
	productManager := productservice.NewService(productRepository, productFreshnessReportRepository, shopRepository, userRepository, auditLogger).
		WithEventLog(eventLogRepository, auditLogger)
	userAdminService := useradminservice.NewService(userRepository, authUserRepository, accountKeys, auditLogger)
	userAdminService.SetRefreshTokenRepository(refreshTokenRepository)
	shopManager := shopservice.NewService(shopRepository, pledgeRepository, buyerCheckRepository, shopReviewRepository, userRepository, auditLogger)
	voucherManager := voucherservice.NewService(voucherRepository, userVoucherRepository, shopRepository)
	sellerCommitService := sellerservice.NewService(pledgeRepository, shopRepository, productRepository, auditLogger)
	commentManager := commentservice.NewService(
		productCommentRepository,
		shopRepository,
		productRepository,
		buyerCheckRepository,
		userRepository,
		auditLogger,
	)
	// The trust score reads comments; the comment service writes them.
	commentManager.SetFreshnessReportRepository(productFreshnessReportRepository)
	shopManager.SetProductCommentRepository(productCommentRepository)
	shopManager.SetPledgeIntegrityReader(integrityAdapter{service: integrityManager})
	shopManager.SetShopIntegrityManager(integrityManager)
	sellerCommitService.SetIntegrityManager(integrityManager)
	buyerCheckService := buyerservice.NewService(pledgeRepository, buyerCheckRepository, userRepository, visionScorer, auditLogger)
	// Names for the reader's own check history; ids alone are unreadable.
	buyerCheckService.SetCatalogue(productRepository, shopRepository)
	bundleTokenService := bundletokenservice.NewService(cfg.JWTSecret, "vngrocery", 30*time.Minute, bundleTokenUseRepository)
	bundleTokenService.SetObserver(metrics)
	bundleTokenService.StartCleanup(appCtx, 10*time.Minute, 500)
	buyerCheckService.SetBundleTokenVerifier(bundleTokenService)
	buyerCheckService.SetObserver(metrics)
	// Both per-user quotas read their limits from the same settings document,
	// so an admin raising one does not have to know which service enforces it.
	settingsService := settingsservice.NewService(settingsRepository, auditLogger)
	productManager.SetSettings(settingsService)
	buyerCheckService.SetSettings(settingsService)
	// Wire IPFS and Besu anchoring without any server AI scorer: on-device ONNX
	// freshness reports are verified & queued for Besu anchoring directly on creation,
	// while manual reports wait for admin approval before anchoring.
	productManager.SetFreshnessReviewDeps(ipfsClient, nil, integrityManager)
	authMiddleware := middleware.NewAuthRequired(jwtService)
	authMiddleware.SetUserRepository(userRepository)
	adminMiddleware := middleware.NewAdminRequired(userRepository)
	sellerMiddleware := middleware.NewSellerRequired(userRepository)
	healthHandler := handler.NewHealthHandler()
	docsHandler := handler.NewDocsHandler()
	authHandler := handler.NewAuthHandler(accountService)
	adminUserHandler := handler.NewAdminUserHandler(userAdminService)
	settingsHandler := handler.NewSettingsHandler(settingsService)
	adminStatsManager := adminstatsservice.NewService(
		userRepository,
		shopRepository,
		productRepository,
		productFreshnessReportRepository,
		buyerCheckRepository,
		productCommentRepository,
		voucherRepository,
		userVoucherRepository,
	)
	adminStatsManager.SetPledgeRepository(pledgeRepository)
	adminStatsHandler := handler.NewAdminStatsHandler(adminStatsManager)
	var explorerChain blockscanservice.ExplorerChain
	if besuClient != nil {
		explorerChain = besuClient
	}
	blockscanManager := blockscanservice.NewService(
		explorerChain,
		pledgeRepository,
		shopRepository,
		productRepository,
		productFreshnessReportRepository,
	)
	blockscanHandler := handler.NewBlockscanHandler(blockscanManager)
	eventLogHandler := handler.NewEventLogHandler(auditQueryService)
	productHandler := handler.NewProductHandler(productManager)
	sellerHandler := handler.NewSellerHandler(visionScorer, sellerCommitService)
	sellerHandler.SetBundleTokenIssuer(bundleTokenService)
	buyerHandler := handler.NewBuyerHandler(buyerCheckService)
	uploadCfg := handler.NewMediaUploadConfigForRuntime(
		int64(mustParseInt(cfg.MediaMaxImageBytes, 10<<20)),
		splitCommaSeparated(cfg.MediaAllowedTypes),
	)
	sellerHandler.SetUploadConfig(uploadCfg)
	buyerHandler.SetUploadConfig(uploadCfg)
	if ipfsClient != nil {
		uploader := ipfsUploadAdapter{client: ipfsClient}
		sellerHandler.SetUploader(uploader)
		buyerHandler.SetUploader(uploader)
	}
	mediaHandler := handler.NewMediaHandler(ipfsUploadAdapterOrNil(ipfsClient), uploadCfg)
	if ipfsClient != nil {
		mediaHandler.SetFetcher(ipfsClient)
	}
	mediaHandler.SetClipUploadConfig(handler.NewClipUploadConfigForRuntime(
		int64(mustParseInt(cfg.MediaMaxClipBytes, 50<<20)),
		splitCommaSeparated(cfg.MediaAllowedClipTypes),
	))
	shopHandler := handler.NewShopHandler(shopManager)
	commentHandler := handler.NewCommentHandler(commentManager)
	voucherHandler := handler.NewVoucherHandler(voucherManager)
	// Likes and follows are stored directly in MongoDB for instant UX without
	// queuing blockchain transactions; Besu is reserved for pledges, shops,
	// and verified freshness evidence.
	engagementManager := engagementservice.NewService(
		engagementRepository,
		shopRepository,
		productRepository,
		auditLogger,
		nil,
	)
	engagementHandler := handler.NewEngagementHandler(engagementManager)

	// Notifications are raised by whichever service made the decision, so they
	// are set after those services exist rather than passed to a constructor.
	notificationManager := notificationservice.NewService(notificationRepository)
	notificationHandler := handler.NewNotificationHandler(notificationManager)
	productManager.SetNotifier(notificationManager)
	shopManager.SetNotifier(notificationManager)
	commentManager.SetNotifier(notificationManager)
	// Suggestions read the same shop listing the discovery screens use, so they
	// can never point at a shop those screens would have hidden.
	recommendationManager := recommendservice.NewService(
		shopManager,
		productRepository,
		shopReviewRepository,
		buyerCheckRepository,
		userVoucherRepository,
		voucherRepository,
	)
	recommendationHandler := handler.NewRecommendationHandler(recommendationManager)

	engine := router.New(router.Dependencies{
		HealthHandler:             healthHandler,
		DocsHandler:               docsHandler,
		AuthHandler:               authHandler,
		AdminUserHandler:          adminUserHandler,
		SettingsHandler:           settingsHandler,
		AdminStatsHandler:         adminStatsHandler,
		BlockscanHandler:          blockscanHandler,
		EventLogHandler:           eventLogHandler,
		MediaHandler:              mediaHandler,
		ProductHandler:            productHandler,
		SellerHandler:             sellerHandler,
		BuyerHandler:              buyerHandler,
		ShopHandler:               shopHandler,
		CommentHandler:            commentHandler,
		VoucherHandler:            voucherHandler,
		RecommendationHandler:     recommendationHandler,
		EngagementHandler:         engagementHandler,
		NotificationHandler:       notificationHandler,
		AuthMiddleware:            authMiddleware,
		AdminMiddleware:           adminMiddleware,
		SellerMiddleware:          sellerMiddleware,
		Metrics:                   metrics,
		RateLimitStore:            rateLimitStore,
		RateLimitMaxRequests:      parseLimit(cfg.RateLimitMaxRequests, 120),
		RateLimitWindow:           time.Duration(mustParseInt(cfg.RateLimitWindowSec, 60)) * time.Second,
		AdminRateLimitMaxRequests: parseLimit(cfg.AdminRateLimitMaxRequests, 180),
		AdminRateLimitWindow:      time.Duration(mustParseInt(cfg.AdminRateLimitWindowSec, 60)) * time.Second,
	})

	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           engine,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- server.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server stopped unexpectedly: %v", err)
		}
	case <-appCtx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("graceful shutdown failed: %v", err)
		}
	}
}

type besuClientAdapter struct {
	client *besupkg.Client
}

type ipfsUploadAdapter struct {
	client *ipfspkg.Client
}

func ipfsUploadAdapterOrNil(client *ipfspkg.Client) handler.ImageUploader {
	if client == nil {
		return nil
	}
	return ipfsUploadAdapter{client: client}
}

func (a ipfsUploadAdapter) AddBytes(ctx context.Context, filename string, data []byte) (handler.ImageUploadResult, error) {
	result, err := a.client.AddBytes(ctx, filename, data)
	if err != nil {
		return handler.ImageUploadResult{}, err
	}
	return handler.ImageUploadResult{
		CID:        result.CID,
		GatewayURL: result.GatewayURL,
	}, nil
}

func (a besuClientAdapter) CommitHash(ctx context.Context, recordID, dataHash string, timestamp time.Time, version int) (integrityservice.CommitResult, error) {
	result, err := a.client.CommitHash(ctx, recordID, dataHash, timestamp, version)
	mapped := integrityservice.CommitResult{
		TxHash:      result.TxHash,
		BlockNumber: result.BlockNumber,
		BlockTime:   result.BlockTime,
		Mined:       result.Mined,
	}
	if err != nil {
		return mapped, err
	}
	return mapped, nil
}

func (a besuClientAdapter) RevokeHash(ctx context.Context, recordID string, version int) (integrityservice.CommitResult, error) {
	result, err := a.client.RevokeHash(ctx, recordID, version)
	mapped := integrityservice.CommitResult{
		TxHash:      result.TxHash,
		BlockNumber: result.BlockNumber,
		BlockTime:   result.BlockTime,
		Mined:       result.Mined,
	}
	if err != nil {
		return mapped, err
	}
	return mapped, nil
}

func (a besuClientAdapter) Verify(ctx context.Context, recordID, dataHash string) (bool, error) {
	return a.client.Verify(ctx, recordID, dataHash)
}

func (a besuClientAdapter) GetLatest(ctx context.Context, recordID string) (integrityservice.LatestRecord, error) {
	result, err := a.client.GetLatest(ctx, recordID)
	if err != nil {
		return integrityservice.LatestRecord{}, err
	}
	return integrityservice.LatestRecord{
		DataHash:  result.DataHash,
		Timestamp: result.Timestamp,
		Version:   result.Version,
		IsRevoked: result.IsRevoked,
		IsPresent: result.IsPresent,
	}, nil
}

func (a besuClientAdapter) Receipt(ctx context.Context, txHash string) (integrityservice.CommitResult, error) {
	result, err := a.client.Receipt(ctx, txHash)
	if err != nil {
		return integrityservice.CommitResult{}, err
	}
	return integrityservice.CommitResult{
		TxHash:      result.TxHash,
		BlockNumber: result.BlockNumber,
		BlockTime:   result.BlockTime,
		Mined:       result.Mined,
	}, nil
}

type integrityAdapter struct {
	service *integrityservice.Service
}

func (a integrityAdapter) GetPledgeIntegrity(ctx context.Context, pledge domain.Pledge) (shopservice.PledgeIntegrityView, error) {
	result, err := a.service.GetPledgeIntegrity(ctx, pledge)
	if err != nil {
		return shopservice.PledgeIntegrityView{}, err
	}
	return shopservice.PledgeIntegrityView{
		PledgeID:          result.PledgeID,
		ShopID:            result.ShopID,
		DataHash:          result.DataHash,
		ProvidedDataHash:  result.ProvidedDataHash,
		ChainTxHash:       result.ChainTxHash,
		ChainBlockNumber:  result.ChainBlockNumber,
		ChainAnchorStatus: result.ChainAnchorStatus,
		ChainAnchorTime:   result.ChainAnchorTime,
		IntegrityStatus:   result.IntegrityStatus,
		OnChainMatch:      result.OnChainMatch,
		ProvidedHashMatch: result.ProvidedHashMatch,
		OnChainDataHash:   result.OnChainDataHash,
		OnChainVersion:    result.OnChainVersion,
		OnChainTimestamp:  result.OnChainTimestamp,
		OnChainPresent:    result.OnChainPresent,
		MismatchReason:    result.MismatchReason,
		LastCheckedAt:     result.LastCheckedAt,
		CanReanchor:       result.CanReanchor,
		CanRevoke:         result.CanRevoke,
	}, nil
}

func (a integrityAdapter) VerifyPledgeHash(ctx context.Context, pledge domain.Pledge, dataHash string) (shopservice.PledgeIntegrityView, error) {
	result, err := a.service.VerifyPledgeHash(ctx, pledge, dataHash)
	if err != nil {
		return shopservice.PledgeIntegrityView{}, err
	}
	return shopservice.PledgeIntegrityView{
		PledgeID:          result.PledgeID,
		ShopID:            result.ShopID,
		DataHash:          result.DataHash,
		ProvidedDataHash:  result.ProvidedDataHash,
		ChainTxHash:       result.ChainTxHash,
		ChainBlockNumber:  result.ChainBlockNumber,
		ChainAnchorStatus: result.ChainAnchorStatus,
		ChainAnchorTime:   result.ChainAnchorTime,
		IntegrityStatus:   result.IntegrityStatus,
		OnChainMatch:      result.OnChainMatch,
		ProvidedHashMatch: result.ProvidedHashMatch,
		OnChainDataHash:   result.OnChainDataHash,
		OnChainVersion:    result.OnChainVersion,
		OnChainTimestamp:  result.OnChainTimestamp,
		OnChainPresent:    result.OnChainPresent,
		MismatchReason:    result.MismatchReason,
		LastCheckedAt:     result.LastCheckedAt,
		CanReanchor:       result.CanReanchor,
		CanRevoke:         result.CanRevoke,
	}, nil
}

func (a integrityAdapter) ReanchorPledge(ctx context.Context, pledge domain.Pledge) (domain.Pledge, error) {
	return a.service.ReanchorPledge(ctx, pledge)
}

func (a integrityAdapter) RevokePledge(ctx context.Context, pledge domain.Pledge) (domain.Pledge, error) {
	return a.service.RevokePledge(ctx, pledge)
}

func mustParseInt(raw string, fallback int) int {
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

// parseLimit reads a request cap that 0 is allowed to switch off.
//
// mustParseInt folds 0 back into its fallback, which is right for a TTL or a
// pool size but leaves no way to turn a rate limit off: the middleware already
// treats a cap of 0 as "let everything through" and could never be reached.
func parseLimit(raw string, fallback int) int {
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return fallback
	}
	return value
}

func mustParseUint(raw string, fallback uint64) uint64 {
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || value == 0 {
		return fallback
	}
	return value
}

func splitCommaSeparated(raw string) []string {
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		result = append(result, trimmed)
	}
	return result
}

type alertAdapter struct {
	client alertpkg.IntegrityNotifier
}

func (a alertAdapter) NotifyIntegrityMismatch(ctx context.Context, payload integrityservice.IntegrityAlertPayload) error {
	return a.client.NotifyIntegrityMismatch(ctx, alertpkg.IntegrityMismatchPayload{
		Event:            "pledge.integrity_mismatch_detected",
		PledgeID:         payload.PledgeID,
		ShopID:           payload.ShopID,
		CreatedByUserID:  payload.CreatedByUserID,
		DataHash:         payload.DataHash,
		ChainTxHash:      payload.ChainTxHash,
		IntegrityStatus:  payload.IntegrityStatus,
		DetectedAt:       payload.DetectedAt,
		OnChainDataHash:  payload.OnChainDataHash,
		OnChainVersion:   payload.OnChainVersion,
		OnChainTimestamp: payload.OnChainTimestamp,
	})
}
