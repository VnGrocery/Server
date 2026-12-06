package handler

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"vngrocery/internal/api/dto"
)

type ImageFetcher interface {
	FetchBytes(ctx context.Context, cid string, maxBytes int64) ([]byte, error)
}

type MediaHandler struct {
	uploader  ImageUploader
	fetcher   ImageFetcher
	uploadCfg mediaUploadConfig
	clipCfg   clipUploadConfig
}

func NewMediaHandler(uploader ImageUploader, uploadCfg mediaUploadConfig) *MediaHandler {
	return &MediaHandler{
		uploader:  uploader,
		uploadCfg: uploadCfg,
		clipCfg:   newClipUploadConfig(0, nil),
	}
}

// SetClipUploadConfig overrides the clip limits, which default to 50 MiB and
// the phone-recordable formats when this is never called.
func (h *MediaHandler) SetClipUploadConfig(cfg clipUploadConfig) {
	h.clipCfg = cfg
}

func (h *MediaHandler) SetFetcher(fetcher ImageFetcher) {
	h.fetcher = fetcher
}

// ServeIPFS proxies IPFS blobs through the API origin so mobile devices,
// emulators, and the admin web console can render images/clips/certificates
// without requiring direct reachability to port 8080.
func (h *MediaHandler) ServeIPFS(c *gin.Context) {
	if h.fetcher == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "IPFS gateway is not configured"})
		return
	}
	cid := strings.TrimSpace(c.Param("cid"))
	if cid == "" || strings.ContainsAny(cid, "/\\..") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid cid"})
		return
	}
	maxBytes := h.clipCfg.maxClipBytes
	if maxBytes < 50<<20 {
		maxBytes = 50 << 20
	}
	data, err := h.fetcher.FetchBytes(c.Request.Context(), cid, maxBytes)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "could not fetch media from IPFS"})
		return
	}
	contentType := sanitizeMediaContentType(http.DetectContentType(data))
	c.Header("Content-Type", contentType)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	if contentType == "application/octet-stream" {
		c.Header("Content-Disposition", `attachment; filename="`+cid+`"`)
	}
	http.ServeContent(c.Writer, c.Request, cid, time.Time{}, bytes.NewReader(data))
}

func sanitizeMediaContentType(detected string) string {
	mimeType := strings.ToLower(strings.TrimSpace(strings.Split(detected, ";")[0]))
	switch mimeType {
	case "image/jpeg", "image/png", "image/webp", "image/gif", "application/pdf":
		return mimeType
	}
	if strings.HasPrefix(mimeType, "video/") || strings.HasPrefix(mimeType, "audio/") {
		return mimeType
	}
	return "application/octet-stream"
}

func (h *MediaHandler) UploadImage(c *gin.Context) {
	fileHeader, err := c.FormFile("image")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "image file is required in multipart field 'image'"})
		return
	}

	payload, err := readMultipartImage(fileHeader, h.uploadCfg)
	if err != nil {
		status := http.StatusBadRequest
		if payload.data == nil && fileHeader != nil && fileHeader.Size > h.uploadCfg.maxImageBytes {
			status = http.StatusRequestEntityTooLarge
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}

	response := dto.MediaImageUploadResponse{
		ImageHash:   sha256Hex(payload.data),
		ContentType: payload.contentType,
		SizeBytes:   int64(len(payload.data)),
	}

	if h.uploader != nil {
		uploaded, uploadErr := h.uploader.AddBytes(c.Request.Context(), payload.filename, payload.data)
		if uploadErr != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": uploadErr.Error()})
			return
		}
		response.ImageCID = uploaded.CID
		response.GatewayURL = uploaded.GatewayURL
	}

	c.JSON(http.StatusCreated, response)
}

type imageUploadService interface {
	AddBytes(ctx context.Context, filename string, data []byte) (ImageUploadResult, error)
}

// UploadClip stores a product demo video or audio clip and returns its CID.
//
// Separate from UploadImage rather than one endpoint with a type switch: the
// size limit and the accepted content types are the whole difference between
// them, and a single endpoint would have to accept the video limit for photos.
func (h *MediaHandler) UploadClip(c *gin.Context) {
	fileHeader, err := c.FormFile("clip")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "clip file is required in multipart field 'clip'"})
		return
	}

	payload, err := readMultipartClip(fileHeader, h.clipCfg)
	if err != nil {
		status := http.StatusBadRequest
		if fileHeader.Size > h.clipCfg.maxClipBytes {
			status = http.StatusRequestEntityTooLarge
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}

	response := dto.MediaClipUploadResponse{
		ClipHash:    sha256Hex(payload.data),
		ContentType: payload.contentType,
		SizeBytes:   int64(len(payload.data)),
	}

	if h.uploader != nil {
		uploaded, uploadErr := h.uploader.AddBytes(c.Request.Context(), payload.filename, payload.data)
		if uploadErr != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": uploadErr.Error()})
			return
		}
		response.ClipCID = uploaded.CID
		response.GatewayURL = uploaded.GatewayURL
	}

	c.JSON(http.StatusCreated, response)
}
