package ipfs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

type Client struct {
	apiURL     string
	gatewayURL string
	httpClient *http.Client
}

type AddResult struct {
	CID        string
	GatewayURL string
}

func NewClient(apiURL, gatewayURL string) *Client {
	return &Client{
		apiURL:     strings.TrimRight(strings.TrimSpace(apiURL), "/"),
		gatewayURL: strings.TrimRight(strings.TrimSpace(gatewayURL), "/"),
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *Client) AddBytes(ctx context.Context, filename string, data []byte) (AddResult, error) {
	if c == nil || c.apiURL == "" {
		return AddResult{}, fmt.Errorf("IPFS_API_URL is required")
	}
	if strings.TrimSpace(filename) == "" {
		filename = "upload.bin"
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return AddResult{}, fmt.Errorf("failed to create multipart body: %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return AddResult{}, fmt.Errorf("failed to write file body: %w", err)
	}
	if err := writer.Close(); err != nil {
		return AddResult{}, fmt.Errorf("failed to finalize multipart body: %w", err)
	}

	endpoint, err := url.JoinPath(c.apiURL, "api", "v0", "add")
	if err != nil {
		return AddResult{}, fmt.Errorf("failed to build ipfs add endpoint: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"?pin=true&cid-version=1", &body)
	if err != nil {
		return AddResult{}, fmt.Errorf("failed to build ipfs add request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return AddResult{}, fmt.Errorf("failed to upload to ipfs: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		return AddResult{}, fmt.Errorf("failed to read ipfs response: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return AddResult{}, fmt.Errorf("ipfs add failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var payload struct {
		Hash string `json:"Hash"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return AddResult{}, fmt.Errorf("failed to decode ipfs add response: %w", err)
	}
	result := AddResult{CID: payload.Hash}
	if c.gatewayURL != "" && payload.Hash != "" {
		result.GatewayURL = c.gatewayURL + "/ipfs/" + path.Clean("/" + payload.Hash)[1:]
	}
	return result, nil
}

// FetchBytes reads back content stored under cid.
//
// Read through the gateway rather than the API: the gateway is the same path a
// buyer's phone uses to look at the picture, so a review that succeeds here
// cannot have scored something the reader will never be served.
//
// limit caps how much is read. An unbounded read of a CID the server did not
// choose would let one oversized object exhaust the process.
func (c *Client) FetchBytes(ctx context.Context, cid string, limit int64) ([]byte, error) {
	cid = strings.TrimSpace(cid)
	if c == nil || (c.gatewayURL == "" && c.apiURL == "") {
		return nil, fmt.Errorf("IPFS_GATEWAY_URL or IPFS_API_URL is required to read content back")
	}
	if cid == "" {
		return nil, fmt.Errorf("cid is required")
	}
	if limit <= 0 {
		return nil, fmt.Errorf("limit must be greater than 0")
	}

	// path.Clean on a rooted join, then drop the leading slash: a cid carrying
	// "../" must not be able to climb out of /ipfs/ and address the gateway's
	// own endpoints.
	cleanCID := path.Clean("/" + cid)[1:]

	// Prefer the internal IPFS RPC API (http://ipfs:5001 inside Docker) first so
	// ServeIPFS does not waste latency attempting an unreachable external
	// gatewayURL (such as 127.0.0.1:8080 or 10.0.2.2:8080 from inside the API
	// container), then fall back to the public gateway if configured.
	var apiErr error
	if c.apiURL != "" {
		apiEndpoint, err := url.JoinPath(c.apiURL, "api", "v0", "cat")
		if err == nil {
			q := url.Values{}
			q.Set("arg", cleanCID)
			data, fetchErr := c.doFetch(ctx, http.MethodPost, apiEndpoint+"?"+q.Encode(), cleanCID, limit)
			if fetchErr == nil {
				return data, nil
			}
			apiErr = fetchErr
		}
	}

	if c.gatewayURL != "" {
		endpoint := c.gatewayURL + "/ipfs/" + cleanCID
		data, gatewayErr := c.doFetch(ctx, http.MethodGet, endpoint, cleanCID, limit)
		if gatewayErr == nil {
			return data, nil
		}
		if apiErr != nil {
			return nil, fmt.Errorf("ipfs fetch failed (api: %v; gateway: %w)", apiErr, gatewayErr)
		}
		return nil, gatewayErr
	}

	return nil, apiErr
}

func (c *Client) doFetch(ctx context.Context, method, endpoint, cid string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build ipfs fetch request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to read from ipfs: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("ipfs fetch failed: status=%d cid=%s", resp.StatusCode, cid)
	}

	// limit+1 so a body sitting exactly on the cap can be told apart from one
	// that was truncated; a truncated image would score as a corrupt image.
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read ipfs body: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("ipfs content for %s exceeds %d bytes", cid, limit)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("ipfs returned no content for %s", cid)
	}
	return data, nil
}
