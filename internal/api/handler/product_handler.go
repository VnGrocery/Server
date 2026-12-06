package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"vngrocery/internal/api/dto"
	"vngrocery/internal/api/middleware"
	"vngrocery/internal/domain"
	productsvc "vngrocery/internal/service/product"
)

type ProductService interface {
	History(ctx context.Context, input productsvc.HistoryInput) (productsvc.ProductHistory, error)
	Market(ctx context.Context, product domain.Product, windowDays int) (productsvc.MarketPrice, error)
	Create(ctx context.Context, input productsvc.CreateInput) (domain.Product, error)
	Update(ctx context.Context, input productsvc.UpdateInput) (domain.Product, error)
	Delete(ctx context.Context, input productsvc.DeleteInput) (domain.Product, error)
	Moderate(ctx context.Context, input productsvc.ModerateInput) (domain.Product, error)
	ReviewCertification(ctx context.Context, input productsvc.ReviewCertificationInput) (domain.Product, error)
	ListCertifications(ctx context.Context, moderatorUserID, status string) ([]productsvc.CertificationView, error)
	BulkUpsert(ctx context.Context, input productsvc.BulkUpsertInput) ([]domain.Product, error)
	GetByID(ctx context.Context, shopID, productID string) (domain.Product, error)
	List(ctx context.Context, input productsvc.ListInput) ([]domain.Product, error)
	CreateFreshnessReport(ctx context.Context, input productsvc.FreshnessReportInput) (domain.ProductFreshnessReport, error)
	ModerateFreshnessReport(ctx context.Context, input productsvc.ModerateFreshnessReportInput) (domain.ProductFreshnessReport, error)
	ListFreshnessReports(ctx context.Context, shopID, productID string) ([]domain.ProductFreshnessReport, error)
	ListFreshnessReportsAdmin(ctx context.Context, input productsvc.ListFreshnessReportAdminInput) (productsvc.ListFreshnessReportAdminResult, error)
}

type ProductHandler struct {
	products ProductService
}

func NewProductHandler(products ProductService) *ProductHandler {
	return &ProductHandler{products: products}
}

func (h *ProductHandler) Create(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	var request dto.UpsertProductRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON payload"})
		return
	}

	product, err := h.products.Create(c.Request.Context(), productsvc.CreateInput{
		ShopID:         c.Param("shopId"),
		OwnerUserID:    principal.UserID,
		Name:           request.Name,
		Description:    request.Description,
		Category:       request.Category,
		Tags:           request.Tags,
		ImageURLs:      request.ImageURLs,
		Specs:          toDomainSpecs(request.Specs),
		DescBlocks:     toDomainDescBlocks(request.DescBlocks),
		Certifications: toDomainCertifications(request.Certifications),
		Videos:         toDomainMedia(request.Videos),
		Audios:         toDomainMedia(request.Audios),
		FreshnessNote:  request.FreshnessNote,
		FreshnessScore: request.FreshnessScore,
		Price:          request.Price,
		Unit:           request.Unit,
		Currency:       request.Currency,
		Status:         request.Status,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, toProductResponse(product))
}

func (h *ProductHandler) Update(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	var request dto.UpsertProductRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON payload"})
		return
	}

	product, err := h.products.Update(c.Request.Context(), productsvc.UpdateInput{
		ChangeReason:    request.ChangeReason,
		ProductID:       c.Param("productId"),
		ShopID:          c.Param("shopId"),
		OwnerUserID:     principal.UserID,
		ExpectedVersion: request.ExpectedVersion,
		Name:            request.Name,
		Description:     request.Description,
		Category:        request.Category,
		Tags:            request.Tags,
		ImageURLs:       request.ImageURLs,
		Specs:           toDomainSpecs(request.Specs),
		DescBlocks:      toDomainDescBlocks(request.DescBlocks),
		Certifications:  toDomainCertifications(request.Certifications),
		Videos:          toDomainMedia(request.Videos),
		Audios:          toDomainMedia(request.Audios),
		FreshnessNote:   request.FreshnessNote,
		FreshnessScore:  request.FreshnessScore,
		Price:           request.Price,
		Unit:            request.Unit,
		Currency:        request.Currency,
		Status:          request.Status,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, toProductResponse(product))
}

func (h *ProductHandler) Delete(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	expectedVersion, parseErr := parsePositiveIntQuery(c.Query("expectedVersion"), "expectedVersion")
	if parseErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": parseErr.Error()})
		return
	}

	product, err := h.products.Delete(c.Request.Context(), productsvc.DeleteInput{
		ChangeReason:    c.Query("changeReason"),
		ProductID:       c.Param("productId"),
		ShopID:          c.Param("shopId"),
		OwnerUserID:     principal.UserID,
		ExpectedVersion: expectedVersion,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, toProductResponse(product))
}

func (h *ProductHandler) Moderate(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	var request dto.ModerateProductRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON payload"})
		return
	}

	product, err := h.products.Moderate(c.Request.Context(), productsvc.ModerateInput{
		ProductID:       c.Param("productId"),
		ModeratorUserID: principal.UserID,
		ExpectedVersion: request.ExpectedVersion,
		Status:          request.Status,
		ModerationNote:  request.ModerationNote,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, toProductResponse(product))
}

// ReviewCertification records an admin verdict on one of a product's labels.
func (h *ProductHandler) ReviewCertification(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	var request dto.ReviewCertificationRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON payload"})
		return
	}

	product, err := h.products.ReviewCertification(c.Request.Context(), productsvc.ReviewCertificationInput{
		ProductID:       c.Param("productId"),
		CertID:          c.Param("certId"),
		ModeratorUserID: principal.UserID,
		ExpectedVersion: request.ExpectedVersion,
		Status:          request.Status,
		ReviewNote:      request.ReviewNote,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, toProductResponse(product))
}

// ListCertifications serves the admin review queue.
func (h *ProductHandler) ListCertifications(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	views, err := h.products.ListCertifications(c.Request.Context(), principal.UserID, c.Query("status"))
	if err != nil {
		h.writeError(c, err)
		return
	}

	now := time.Now().UTC()
	response := dto.CertificationQueueResponse{Items: make([]dto.CertificationQueueItem, 0, len(views))}
	for _, view := range views {
		certification := toCertificationResponse([]domain.Certification{view.Certification}, now)[0]
		response.Items = append(response.Items, dto.CertificationQueueItem{
			Certification:  certification,
			ProductID:      view.ProductID,
			ProductName:    view.ProductName,
			ProductVersion: view.ProductVersion,
			ProductStatus:  view.ProductStatus,
			ShopID:         view.ShopID,
			ShopName:       view.ShopName,
			OwnerUserID:    view.OwnerUserID,
			UpdatedAt:      view.ProductUpdated,
		})
	}
	c.JSON(http.StatusOK, response)
}

// toDomainCertifications drops the review fields the client sent. They are
// output-only: trusting them here would let a seller verify their own label.
func toDomainCertifications(items []dto.Certification) []productsvc.CertificationInput {
	if len(items) == 0 {
		return nil
	}
	result := make([]productsvc.CertificationInput, 0, len(items))
	for _, item := range items {
		result = append(result, productsvc.CertificationInput{
			CertID:        item.CertID,
			Kind:          item.Kind,
			Name:          item.Name,
			Issuer:        item.Issuer,
			CertificateNo: item.CertificateNo,
			OCOPStars:     item.OCOPStars,
			IssuedAt:      item.IssuedAt,
			ExpiresAt:     item.ExpiresAt,
			DocumentCID:   item.DocumentCID,
		})
	}
	return result
}

func toCertificationResponse(items []domain.Certification, now time.Time) []dto.Certification {
	if len(items) == 0 {
		return nil
	}
	result := make([]dto.Certification, 0, len(items))
	for _, item := range items {
		result = append(result, dto.Certification{
			CertID:           item.CertID,
			Kind:             item.Kind,
			Name:             item.Name,
			Issuer:           item.Issuer,
			CertificateNo:    item.CertificateNo,
			OCOPStars:        item.OCOPStars,
			IssuedAt:         item.IssuedAt,
			ExpiresAt:        item.ExpiresAt,
			DocumentCID:      item.DocumentCID,
			Status:           item.Status,
			ReviewNote:       item.ReviewNote,
			ReviewedByUserID: item.ReviewedByUserID,
			ReviewedAt:       item.ReviewedAt,
			Expired:          item.Expired(now),
		})
	}
	return result
}

func toDomainMedia(items []dto.MediaRef) []productsvc.MediaInput {
	if len(items) == 0 {
		return nil
	}
	result := make([]productsvc.MediaInput, 0, len(items))
	for _, item := range items {
		result = append(result, productsvc.MediaInput{
			CID:         item.CID,
			ContentType: item.ContentType,
			Title:       item.Title,
			DurationSec: item.DurationSec,
			SizeBytes:   item.SizeBytes,
		})
	}
	return result
}

func toMediaResponse(items []domain.MediaRef) []dto.MediaRef {
	if len(items) == 0 {
		return nil
	}
	result := make([]dto.MediaRef, 0, len(items))
	for _, item := range items {
		result = append(result, dto.MediaRef{
			CID:         item.CID,
			ContentType: item.ContentType,
			Title:       item.Title,
			DurationSec: item.DurationSec,
			SizeBytes:   item.SizeBytes,
		})
	}
	return result
}

func (h *ProductHandler) BulkUpsert(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	var request dto.BulkUpsertProductRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON payload"})
		return
	}

	items := make([]productsvc.BulkUpsertItemInput, 0, len(request.Items))
	for _, item := range request.Items {
		items = append(items, productsvc.BulkUpsertItemInput{
			ChangeReason:    item.ChangeReason,
			ProductID:       item.ProductID,
			ExpectedVersion: item.ExpectedVersion,
			Name:            item.Name,
			Description:     item.Description,
			Category:        item.Category,
			Tags:            item.Tags,
			ImageURLs:       item.ImageURLs,
			Specs:           toDomainSpecs(item.Specs),
			DescBlocks:      toDomainDescBlocks(item.DescBlocks),
			Certifications:  toDomainCertifications(item.Certifications),
			Videos:          toDomainMedia(item.Videos),
			Audios:          toDomainMedia(item.Audios),
			FreshnessNote:   item.FreshnessNote,
			FreshnessScore:  item.FreshnessScore,
			Price:           item.Price,
			Unit:            item.Unit,
			Currency:        item.Currency,
			Status:          item.Status,
		})
	}
	products, err := h.products.BulkUpsert(c.Request.Context(), productsvc.BulkUpsertInput{
		ShopID:      c.Param("shopId"),
		OwnerUserID: principal.UserID,
		Items:       items,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}
	response := dto.ProductListResponse{Items: make([]dto.ProductResponse, 0, len(products))}
	for _, product := range products {
		response.Items = append(response.Items, toProductResponse(product))
	}
	c.JSON(http.StatusOK, response)
}

func (h *ProductHandler) GetByID(c *gin.Context) {
	product, err := h.products.GetByID(c.Request.Context(), c.Param("shopId"), c.Param("productId"))
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, toProductResponse(product))
}

func (h *ProductHandler) List(c *gin.Context) {
	products, err := h.products.List(c.Request.Context(), productsvc.ListInput{
		ShopID:   c.Param("shopId"),
		Query:    c.Query("q"),
		Category: c.Query("category"),
		Tag:      c.Query("tag"),
		Sort:     c.Query("sort"),
	})
	if err != nil {
		h.writeError(c, err)
		return
	}

	items := make([]dto.ProductResponse, 0, len(products))
	for _, product := range products {
		items = append(items, toProductResponse(product))
	}
	c.JSON(http.StatusOK, dto.ProductListResponse{Items: items})
}

func (h *ProductHandler) ListSeller(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}
	products, err := h.products.List(c.Request.Context(), productsvc.ListInput{ShopID: c.Param("shopId"), Query: c.Query("q"), Category: c.Query("category"), Tag: c.Query("tag"), Sort: c.Query("sort"), OwnerUserID: principal.UserID, IncludeAllStatuses: true})
	if err != nil {
		h.writeError(c, err)
		return
	}
	items := make([]dto.ProductResponse, 0, len(products))
	for _, product := range products {
		items = append(items, toProductResponse(product))
	}
	c.JSON(http.StatusOK, dto.ProductListResponse{Items: items})
}

func (h *ProductHandler) CreateFreshnessReport(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	var request dto.CreateProductFreshnessReportRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON payload"})
		return
	}

	report, err := h.products.CreateFreshnessReport(c.Request.Context(), productsvc.FreshnessReportInput{
		ShopID:         c.Param("shopId"),
		ProductID:      c.Param("productId"),
		ReporterUserID: principal.UserID,
		Score:          request.Score,
		Category:       request.Category,
		Confidence:     request.Confidence,
		Comment:        request.Comment,
		ImageHash:      request.ImageHash,
		ImageCID:       request.ImageCID,
		ScoreSource:    request.ScoreSource,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, toProductFreshnessReportResponse(report))
}

func (h *ProductHandler) ListFreshnessReports(c *gin.Context) {
	reports, err := h.products.ListFreshnessReports(c.Request.Context(), c.Param("shopId"), c.Param("productId"))
	if err != nil {
		h.writeError(c, err)
		return
	}

	items := make([]dto.ProductFreshnessReportResponse, 0, len(reports))
	for _, report := range reports {
		items = append(items, toProductFreshnessReportResponse(report))
	}
	c.JSON(http.StatusOK, dto.ProductFreshnessReportListResponse{Items: items})
}

func (h *ProductHandler) ListFreshnessReportsAdmin(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	page, pageSize, err := parsePagination(c.Query("page"), c.Query("pageSize"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	createdAfter, err := parseOptionalTime(c.Query("createdAfter"), "createdAfter")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	createdBefore, err := parseOptionalTime(c.Query("createdBefore"), "createdBefore")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.products.ListFreshnessReportsAdmin(c.Request.Context(), productsvc.ListFreshnessReportAdminInput{
		ActorUserID:    principal.UserID,
		ReportID:       c.Query("reportId"),
		ShopID:         c.Query("shopId"),
		ProductID:      c.Query("productId"),
		ReporterUserID: c.Query("reporterUserId"),
		Status:         c.Query("status"),
		CreatedAfter:   createdAfter,
		CreatedBefore:  createdBefore,
		Page:           page,
		PageSize:       pageSize,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}

	items := make([]dto.ProductFreshnessReportResponse, 0, len(result.Items))
	for _, report := range result.Items {
		items = append(items, toProductFreshnessReportResponse(report))
	}
	totalPages := 0
	if result.Total > 0 {
		totalPages = (result.Total + result.PageSize - 1) / result.PageSize
	}
	c.JSON(http.StatusOK, dto.ProductFreshnessReportListResponse{
		Items: items,
		Pagination: dto.PaginationResponse{
			Page:       result.Page,
			PageSize:   result.PageSize,
			TotalItems: result.Total,
			TotalPages: totalPages,
		},
	})
}

func (h *ProductHandler) ModerateFreshnessReport(c *gin.Context) {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "authenticated principal was not found in request context"})
		return
	}

	var request dto.ModerateProductFreshnessReportRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON payload"})
		return
	}

	report, err := h.products.ModerateFreshnessReport(c.Request.Context(), productsvc.ModerateFreshnessReportInput{
		ReportID:        c.Param("reportId"),
		ModeratorUserID: principal.UserID,
		ExpectedVersion: request.ExpectedVersion,
		Status:          request.Status,
		ModerationNote:  request.ModerationNote,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, toProductFreshnessReportResponse(report))
}

func (h *ProductHandler) writeError(c *gin.Context, err error) {
	if writeRateLimited(c, err) {
		return
	}
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, productsvc.ErrInvalidProduct):
		status = http.StatusBadRequest
	case errors.Is(err, productsvc.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, productsvc.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, productsvc.ErrVersionConflict):
		status = http.StatusConflict
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

func toProductFreshnessReportResponse(report domain.ProductFreshnessReport) dto.ProductFreshnessReportResponse {
	return dto.ProductFreshnessReportResponse{
		ReportID:          report.ReportID,
		ProductID:         report.ProductID,
		ShopID:            report.ShopID,
		ReporterUserID:    report.ReporterUserID,
		Status:            report.Status,
		ReviewStatus:      report.ReviewStatus,
		ScoreSource:       report.ScoreSource,
		AIScore:           report.AIScore,
		AICategory:        report.AICategory,
		AIConfidence:      report.AIConfidence,
		ReviewNote:        report.ReviewNote,
		ReviewedAt:        report.ReviewedAt,
		ChainAnchorStatus: report.ChainAnchorStatus,
		ChainTxHash:       report.ChainTxHash,
		Version:           report.Version,
		Score:             report.Score,
		Category:          report.Category,
		Confidence:        report.Confidence,
		Comment:           report.Comment,
		ImageHash:         report.ImageHash,
		ImageCID:          report.ImageCID,
		ModeratedByUserID: report.ModeratedByUserID,
		ModerationNote:    report.ModerationNote,
		ModeratedAt:       report.ModeratedAt,
		CreatedAt:         report.CreatedAt,
		UpdatedAt:         report.UpdatedAt,
	}
}

func toDomainSpecs(items []dto.SpecItem) []domain.SpecItem {
	if len(items) == 0 {
		return nil
	}
	result := make([]domain.SpecItem, 0, len(items))
	for _, item := range items {
		result = append(result, domain.SpecItem{Key: item.Key, Value: item.Value})
	}
	return result
}

func toDomainDescBlocks(blocks []dto.DescBlock) []domain.DescBlock {
	if len(blocks) == 0 {
		return nil
	}
	result := make([]domain.DescBlock, 0, len(blocks))
	for _, block := range blocks {
		result = append(result, domain.DescBlock{
			Type:    block.Type,
			Text:    block.Text,
			Items:   block.Items,
			CID:     block.CID,
			Caption: block.Caption,
		})
	}
	return result
}

func toSpecResponse(items []domain.SpecItem) []dto.SpecItem {
	if len(items) == 0 {
		return nil
	}
	result := make([]dto.SpecItem, 0, len(items))
	for _, item := range items {
		result = append(result, dto.SpecItem{Key: item.Key, Value: item.Value})
	}
	return result
}

func toDescBlockResponse(blocks []domain.DescBlock) []dto.DescBlock {
	if len(blocks) == 0 {
		return nil
	}
	result := make([]dto.DescBlock, 0, len(blocks))
	for _, block := range blocks {
		result = append(result, dto.DescBlock{
			Type:    block.Type,
			Text:    block.Text,
			Items:   block.Items,
			CID:     block.CID,
			Caption: block.Caption,
		})
	}
	return result
}

func toProductResponse(product domain.Product) dto.ProductResponse {
	return dto.ProductResponse{
		ProductID:         product.ProductID,
		ShopID:            product.ShopID,
		OwnerUserID:       product.OwnerUserID,
		Name:              product.Name,
		Description:       product.Description,
		Category:          product.Category,
		Tags:              product.Tags,
		ImageURLs:         product.ImageURLs,
		Specs:             toSpecResponse(product.Specs),
		DescBlocks:        toDescBlockResponse(product.DescBlocks),
		Certifications:    toCertificationResponse(product.Certifications, time.Now().UTC()),
		Videos:            toMediaResponse(product.Videos),
		Audios:            toMediaResponse(product.Audios),
		FreshnessNote:     product.FreshnessNote,
		FreshnessScore:    product.FreshnessScore,
		Price:             product.Price,
		Unit:              product.Unit,
		Currency:          product.Currency,
		Status:            product.Status,
		Version:           product.Version,
		ModeratedByUserID: product.ModeratedByUserID,
		ModerationNote:    product.ModerationNote,
		ModeratedAt:       product.ModeratedAt,
		CreatedAt:         product.CreatedAt,
		UpdatedAt:         product.UpdatedAt,
	}
}

// History returns a product's recorded change history and its price series.
func (h *ProductHandler) History(c *gin.Context) {
	windowDays, err := parseOptionalPositiveIntQuery(c.Query("windowDays"), "windowDays")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	history, err := h.products.History(c.Request.Context(), productsvc.HistoryInput{
		ShopID:     c.Param("shopId"),
		ProductID:  c.Param("productId"),
		WindowDays: windowDays,
	})
	if err != nil {
		h.writeError(c, err)
		return
	}

	entries := make([]dto.ProductHistoryEntryResponse, 0, len(history.Entries))
	for _, entry := range history.Entries {
		changes := make([]dto.FieldChangeResponse, 0, len(entry.Changes))
		for _, change := range entry.Changes {
			changes = append(changes, dto.FieldChangeResponse{
				Field:  change.Field,
				Before: change.Before,
				After:  change.After,
			})
		}
		entries = append(entries, dto.ProductHistoryEntryResponse{
			SHA:              entry.SHA,
			ShortSHA:         entry.ShortSHA,
			Reason:           entry.Reason,
			PreviousSHA:      entry.PreviousSHA,
			Sequence:         entry.Sequence,
			Action:           entry.Action,
			Status:           entry.Status,
			ActorUserID:      entry.ActorUserID,
			ActorName:        entry.ActorName,
			OccurredAt:       entry.OccurredAt,
			Verified:         entry.Verified,
			ContentHashValid: entry.ContentHashValid,
			SignatureValid:   entry.SignatureValid,
			ChainLinkValid:   entry.ChainLinkValid,
			PriceAfter:       entry.PriceAfter,
			Changes:          changes,
		})
	}

	points := make([]dto.PricePointResponse, 0, len(history.PriceHistory))
	for _, point := range history.PriceHistory {
		points = append(points, dto.PricePointResponse{At: point.At, Price: point.Price})
	}

	var market *dto.MarketPriceResponse
	if history.Market.Comparable() {
		mapped := toMarketResponse(history.Market)
		market = &mapped
	}

	c.JSON(http.StatusOK, dto.ProductHistoryResponse{
		ProductID:     history.ProductID,
		Entries:       entries,
		ChainVerified: history.ChainVerified,
		PriceHistory:  points,
		WindowDays:    history.WindowDays,
		Market:        market,
	})
}

// Market answers "is this shop's price in line with everyone else's" on its
// own, without the change history the same comparison is embedded in.
//
// A separate endpoint because the two are read at different moments: the
// comparison belongs on the product page every buyer opens, the history on the
// audit view a few of them open, and the history costs one event-log read per
// competing shop.
func (h *ProductHandler) Market(c *gin.Context) {
	windowDays, err := parseOptionalPositiveIntQuery(c.Query("windowDays"), "windowDays")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	product, err := h.products.GetByID(c.Request.Context(), c.Param("shopId"), c.Param("productId"))
	if err != nil {
		h.writeError(c, err)
		return
	}

	market, err := h.products.Market(c.Request.Context(), product, windowDays)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, toMarketResponse(market))
}

func toMarketResponse(market productsvc.MarketPrice) dto.MarketPriceResponse {
	points := make([]dto.PricePointResponse, 0, len(market.History))
	for _, point := range market.History {
		points = append(points, dto.PricePointResponse{At: point.At, Price: point.Price})
	}
	offers := make([]dto.MarketOfferResponse, 0, len(market.Offers))
	for _, offer := range market.Offers {
		offers = append(offers, dto.MarketOfferResponse{
			ShopID:           offer.ShopID,
			ShopName:         offer.ShopName,
			ProductID:        offer.ProductID,
			Price:            offer.Price,
			Currency:         offer.Currency,
			UpdatedAt:        offer.UpdatedAt,
			DeviationPercent: offer.DeviationPercent,
			Flagged:          offer.Flagged,
		})
	}
	return dto.MarketPriceResponse{
		CatalogKey:     market.CatalogKey,
		ShopCount:      market.ShopCount,
		CurrentAverage: market.CurrentAverage,
		CurrentLowest:  market.CurrentLowest,
		CurrentHighest: market.CurrentHighest,
		History:        points,
		Offers:         offers,
		AlertPercent:   market.AlertPercent,
	}
}
