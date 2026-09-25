package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	adminstatssvc "vngrocery/internal/service/adminstats"
)

type AdminStatsService interface {
	Snapshot(ctx context.Context) (adminstatssvc.Snapshot, error)
}

type AdminStatsHandler struct {
	stats AdminStatsService
}

func NewAdminStatsHandler(stats AdminStatsService) *AdminStatsHandler {
	return &AdminStatsHandler{stats: stats}
}

// Get returns the snapshot as the service built it.
//
// No DTO copy: the snapshot is read-only, already carries its json tags, and a
// second identical struct would be one more place for the dashboard's field
// names to drift from the numbers behind them.
func (h *AdminStatsHandler) Get(c *gin.Context) {
	if h == nil || h.stats == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "stats service is not configured"})
		return
	}
	snapshot, err := h.stats.Snapshot(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, snapshot)
}
