package handler

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
)

type mediaUploadConfig struct {
	maxImageBytes int64
	allowedTypes  map[string]struct{}
}

type imageUploadPayload struct {
	filename    string
	contentType string
	data        []byte
}

func newMediaUploadConfig(maxImageBytes int64, allowedTypes []string) mediaUploadConfig {
	allowed := make(map[string]struct{}, len(allowedTypes))
	for _, value := range allowedTypes {
		trimmed := strings.TrimSpace(strings.ToLower(value))
		if trimmed == "" {
			continue
		}
		allowed[trimmed] = struct{}{}
	}
	if maxImageBytes <= 0 {
		maxImageBytes = 10 << 20
	}
	if len(allowed) == 0 {
		allowed["image/jpeg"] = struct{}{}
		allowed["image/png"] = struct{}{}
		allowed["image/webp"] = struct{}{}
	}
	return mediaUploadConfig{
		maxImageBytes: maxImageBytes,
		allowedTypes:  allowed,
	}
}

func NewMediaUploadConfigForRuntime(maxImageBytes int64, allowedTypes []string) mediaUploadConfig {
	return newMediaUploadConfig(maxImageBytes, allowedTypes)
}

type clipUploadConfig struct {
	maxClipBytes int64
	allowedTypes map[string]struct{}
}

func newClipUploadConfig(maxClipBytes int64, allowedTypes []string) clipUploadConfig {
	allowed := make(map[string]struct{}, len(allowedTypes))
	for _, value := range allowedTypes {
		trimmed := strings.TrimSpace(strings.ToLower(value))
		if trimmed == "" {
			continue
		}
		allowed[trimmed] = struct{}{}
	}
	if maxClipBytes <= 0 {
		maxClipBytes = 50 << 20
	}
	if len(allowed) == 0 {
		// The formats a phone actually records. Anything transcoding-heavy is
		// left out: nothing here re-encodes, so an exotic container would be
		// stored and then fail to play on the next device that asked for it.
		for _, value := range []string{
			"video/mp4", "video/webm", "video/quicktime",
			"audio/mpeg", "audio/mp4", "audio/aac", "audio/wav",
		} {
			allowed[value] = struct{}{}
		}
	}
	return clipUploadConfig{maxClipBytes: maxClipBytes, allowedTypes: allowed}
}

func NewClipUploadConfigForRuntime(maxClipBytes int64, allowedTypes []string) clipUploadConfig {
	return newClipUploadConfig(maxClipBytes, allowedTypes)
}

func readMultipartImage(fileHeader *multipart.FileHeader, cfg mediaUploadConfig) (imageUploadPayload, error) {
	return readMultipartMedia(fileHeader, "image", cfg.maxImageBytes, cfg.allowedTypes, contentTypeFromFilename)
}

// readMultipartClip reads a video or audio demo clip.
//
// Same reader as the images, different limits: a clip is an order of magnitude
// larger and its content types have nothing in common with a photo's. Sharing
// the reader is what keeps the size cap, the empty-file check and the
// content-type sniff identical on both paths - a second copy would drift.
func readMultipartClip(fileHeader *multipart.FileHeader, cfg clipUploadConfig) (imageUploadPayload, error) {
	return readMultipartMedia(fileHeader, "clip", cfg.maxClipBytes, cfg.allowedTypes, clipContentTypeFromFilename)
}

func readMultipartMedia(
	fileHeader *multipart.FileHeader,
	field string,
	maxBytes int64,
	allowed map[string]struct{},
	extensionType func(string) string,
) (imageUploadPayload, error) {
	if fileHeader == nil {
		return imageUploadPayload{}, fmt.Errorf("%s file is required in multipart field '%s'", field, field)
	}
	if fileHeader.Size <= 0 {
		return imageUploadPayload{}, fmt.Errorf("%s file must not be empty", field)
	}
	if fileHeader.Size > maxBytes {
		return imageUploadPayload{}, fmt.Errorf("%s file exceeds %d bytes limit", field, maxBytes)
	}

	file, err := fileHeader.Open()
	if err != nil {
		return imageUploadPayload{}, fmt.Errorf("failed to open uploaded %s", field)
	}
	defer file.Close()

	// maxBytes+1 so a file that lied about its Size in the header is still
	// caught by the length check below rather than being silently truncated.
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return imageUploadPayload{}, fmt.Errorf("failed to read uploaded %s", field)
	}
	if len(data) == 0 {
		return imageUploadPayload{}, fmt.Errorf("%s file must not be empty", field)
	}
	if int64(len(data)) > maxBytes {
		return imageUploadPayload{}, fmt.Errorf("%s file exceeds %d bytes limit", field, maxBytes)
	}

	contentType := detectContentType(data)
	if _, ok := allowed[strings.ToLower(contentType)]; !ok {
		if fallback := extensionType(fileHeader.Filename); fallback != "" {
			contentType = fallback
		}
	}
	if _, ok := allowed[strings.ToLower(contentType)]; !ok {
		return imageUploadPayload{}, fmt.Errorf("unsupported %s type: %s", field, contentType)
	}

	return imageUploadPayload{
		filename:    fileHeader.Filename,
		contentType: contentType,
		data:        data,
	}, nil
}

func detectContentType(data []byte) string {
	sniffLen := len(data)
	if sniffLen > 512 {
		sniffLen = 512
	}
	return strings.ToLower(http.DetectContentType(data[:sniffLen]))
}

func contentTypeFromFilename(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

// clipContentTypeFromFilename is the fallback when sniffing fails, which it
// does for m4a and some mp4 variants: http.DetectContentType reads those as
// application/octet-stream.
func clipContentTypeFromFilename(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".wav":
		return "audio/wav"
	default:
		return ""
	}
}

func newImageReader(data []byte) *bytes.Reader {
	return bytes.NewReader(data)
}
