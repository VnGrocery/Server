package dto

type MediaImageUploadResponse struct {
	ImageHash   string `json:"imageHash"`
	ImageCID    string `json:"imageCid,omitempty"`
	GatewayURL  string `json:"gatewayUrl,omitempty"`
	ContentType string `json:"contentType"`
	SizeBytes   int64  `json:"sizeBytes"`
}

// MediaClipUploadResponse is what comes back from a video or audio upload.
//
// clipHash is the sha256 of the bytes as stored, so a client can prove later
// that the clip a buyer watched is the one the seller uploaded.
type MediaClipUploadResponse struct {
	ClipHash    string `json:"clipHash"`
	ClipCID     string `json:"clipCid,omitempty"`
	GatewayURL  string `json:"gatewayUrl,omitempty"`
	ContentType string `json:"contentType"`
	SizeBytes   int64  `json:"sizeBytes"`
}
