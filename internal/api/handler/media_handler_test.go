package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

type imageUploaderStub struct {
	addBytes func(ctx context.Context, filename string, data []byte) (ImageUploadResult, error)
}

func (s imageUploaderStub) AddBytes(ctx context.Context, filename string, data []byte) (ImageUploadResult, error) {
	return s.addBytes(ctx, filename, data)
}

func TestUploadImage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewMediaHandler(imageUploaderStub{
		addBytes: func(ctx context.Context, filename string, data []byte) (ImageUploadResult, error) {
			if filename != "proof.png" {
				t.Fatalf("unexpected filename: %s", filename)
			}
			return ImageUploadResult{CID: "cid-1", GatewayURL: "https://ipfs.example/ipfs/cid-1"}, nil
		},
	}, newMediaUploadConfig(1024*1024, []string{"image/png"}))

	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("image", "proof.png")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}); err != nil {
		t.Fatalf("write image: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	router := gin.New()
	router.POST("/v1/media/images", handler.UploadImage)

	req := httptest.NewRequest(http.MethodPost, "/v1/media/images", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["imageCid"] != "cid-1" {
		t.Fatalf("unexpected payload: %#v", payload)
	}
}

// An m4a recording sniffs as application/octet-stream, so this also checks the
// filename fallback; without it every voice note from a phone would be refused.
func TestUploadClipFallsBackToTheFilenameType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewMediaHandler(imageUploaderStub{
		addBytes: func(ctx context.Context, filename string, data []byte) (ImageUploadResult, error) {
			return ImageUploadResult{CID: "cid-clip", GatewayURL: "https://ipfs.example/ipfs/cid-clip"}, nil
		},
	}, newMediaUploadConfig(0, nil))
	handler.SetClipUploadConfig(newClipUploadConfig(1024, nil))

	rec := postClip(t, handler, "demo.m4a", bytes.Repeat([]byte{0x00}, 64))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["clipCid"] != "cid-clip" {
		t.Fatalf("unexpected payload: %#v", payload)
	}
	if payload["contentType"] != "audio/mp4" {
		t.Fatalf("contentType = %v, want audio/mp4 from the .m4a extension", payload["contentType"])
	}
}

func TestUploadClipRejectsAnOversizeFile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewMediaHandler(nil, newMediaUploadConfig(0, nil))
	handler.SetClipUploadConfig(newClipUploadConfig(32, nil))

	rec := postClip(t, handler, "demo.mp4", bytes.Repeat([]byte{0x00}, 256))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUploadClipRejectsAPhoto(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewMediaHandler(nil, newMediaUploadConfig(0, nil))
	handler.SetClipUploadConfig(newClipUploadConfig(1024, nil))

	rec := postClip(t, handler, "proof.png", []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func postClip(t *testing.T, handler *MediaHandler, filename string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("clip", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write clip: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	router := gin.New()
	router.POST("/v1/media/clips", handler.UploadClip)
	req := httptest.NewRequest(http.MethodPost, "/v1/media/clips", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}
