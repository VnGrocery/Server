package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	blockscansvc "vngrocery/internal/service/blockscan"
)

type BlockscanService interface {
	Overview(ctx context.Context, blockLimit, anchorLimit int, recordType string) (blockscansvc.OverviewResponse, error)
	GetBlock(ctx context.Context, ref string) (*blockscansvc.BlockResponse, error)
	GetTransaction(ctx context.Context, txHash string) (*blockscansvc.TransactionResponse, error)
	LookupRecord(ctx context.Context, recordID string) (*blockscansvc.RecordVerification, error)
	Search(ctx context.Context, query string) (blockscansvc.SearchResponse, error)
}

type BlockscanHandler struct {
	service BlockscanService
}

func NewBlockscanHandler(service BlockscanService) *BlockscanHandler {
	return &BlockscanHandler{service: service}
}

func (h *BlockscanHandler) Overview(c *gin.Context) {
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "blockscan service is not configured"})
		return
	}
	blockLimit, _ := strconv.Atoi(strings.TrimSpace(c.Query("blocks")))
	anchorLimit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))
	recordType := strings.TrimSpace(c.Query("type"))

	resp, err := h.service.Overview(c.Request.Context(), blockLimit, anchorLimit, recordType)
	if err != nil {
		writeBlockscanError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (h *BlockscanHandler) GetBlock(c *gin.Context) {
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "blockscan service is not configured"})
		return
	}
	ref := strings.TrimSpace(c.Param("ref"))
	if ref == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "block number or hash is required"})
		return
	}
	resp, err := h.service.GetBlock(c.Request.Context(), ref)
	if err != nil {
		writeBlockscanError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (h *BlockscanHandler) GetTransaction(c *gin.Context) {
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "blockscan service is not configured"})
		return
	}
	txHash := strings.TrimSpace(c.Param("txHash"))
	if txHash == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "txHash is required"})
		return
	}
	resp, err := h.service.GetTransaction(c.Request.Context(), txHash)
	if err != nil {
		writeBlockscanError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (h *BlockscanHandler) LookupRecord(c *gin.Context) {
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "blockscan service is not configured"})
		return
	}
	recordID := strings.TrimSpace(c.Param("recordId"))
	if recordID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "recordId is required"})
		return
	}
	resp, err := h.service.LookupRecord(c.Request.Context(), recordID)
	if err != nil {
		writeBlockscanError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func (h *BlockscanHandler) Search(c *gin.Context) {
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "blockscan service is not configured"})
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query parameter q is required"})
		return
	}
	resp, err := h.service.Search(c.Request.Context(), q)
	if err != nil {
		writeBlockscanError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func writeBlockscanError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, blockscansvc.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "không tìm thấy khối hoặc giao dịch trên Besu"})
	case errors.Is(err, blockscansvc.ErrChainUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Besu blockchain chưa được bật trên server"})
	case strings.Contains(strings.ToLower(err.Error()), "invalid") || strings.Contains(strings.ToLower(err.Error()), "required"):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
	}
}
