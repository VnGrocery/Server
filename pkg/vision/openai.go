package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	visionservice "vngrocery/internal/service/vision"
	"vngrocery/pkg/config"
)

const openAIResponsesPath = "/responses"

type OpenAIClient struct {
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

func NewOpenAIClient(cfg config.Config) *OpenAIClient {
	return &OpenAIClient{
		baseURL: strings.TrimRight(cfg.OpenAIBaseURL, "/"),
		apiKey:  cfg.OpenAIAPIKey,
		model:   cfg.OpenAIModel,
		httpClient: &http.Client{
			Timeout: 45 * time.Second,
		},
	}
}

func (c *OpenAIClient) ScoreImage(ctx context.Context, image visionservice.ImagePayload) (visionservice.ScoreResult, error) {
	requestBody := openAIResponseRequest{
		Model: c.model,
		Input: []openAIInputItem{
			{
				Role: "system",
				Content: []openAIContentItem{
					{Type: "input_text", Text: sellerScoringInstruction},
				},
			},
			{
				Role: "user",
				Content: []openAIContentItem{
					{Type: "input_text", Text: "Analyze this grocery product image and return a strict JSON freshness and quality assessment."},
					{Type: "input_image", ImageURL: dataURL(image.ContentType, image.Data), Detail: "high"},
				},
			},
		},
		Text: openAITextConfig{
			Format: openAIFormat{
				Type:        "json_schema",
				Name:        "seller_score",
				Description: "Structured freshness and quality score for a grocery product image.",
				Strict:      true,
				Schema: map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"score": map[string]any{
							"type":    "number",
							"minimum": 0,
							"maximum": 10,
						},
						"category": map[string]any{
							"type": "string",
						},
						"confidence": map[string]any{
							"type":    "number",
							"minimum": 0,
							"maximum": 1,
						},
					},
					"required": []string{"score", "category", "confidence"},
				},
			},
		},
	}

	payload, err := json.Marshal(requestBody)
	if err != nil {
		return visionservice.ScoreResult{}, fmt.Errorf("failed to marshal OpenAI request: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+openAIResponsesPath, bytes.NewReader(payload))
	if err != nil {
		return visionservice.ScoreResult{}, fmt.Errorf("failed to create OpenAI request: %w", err)
	}

	request.Header.Set("Authorization", "Bearer "+c.apiKey)
	request.Header.Set("Content-Type", "application/json")

	response, err := c.httpClient.Do(request)
	if err != nil {
		return visionservice.ScoreResult{}, fmt.Errorf("%w: failed to call OpenAI Responses API: %v", visionservice.ErrProviderUnavailable, err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return visionservice.ScoreResult{}, fmt.Errorf("failed to read OpenAI response body: %w", err)
	}

	if response.StatusCode >= http.StatusBadRequest {
		// Classify by the provider's status. Everything here used to come back
		// as a plain error, which the handler reported as 500 - telling the
		// seller our server had broken when in fact the key was rejected, the
		// quota was spent, or OpenAI itself was down.
		return visionservice.ScoreResult{}, fmt.Errorf("%w: OpenAI API returned status %d: %s", providerErrorFor(response.StatusCode), response.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed openAIResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return visionservice.ScoreResult{}, fmt.Errorf("failed to decode OpenAI response: %w", err)
	}

	outputText := parsed.extractOutputText()
	if strings.TrimSpace(outputText) == "" {
		return visionservice.ScoreResult{}, errors.New("OpenAI response did not contain output_text")
	}

	var result visionservice.ScoreResult
	if err := json.Unmarshal([]byte(outputText), &result); err != nil {
		return visionservice.ScoreResult{}, fmt.Errorf("failed to decode structured OpenAI output: %w", err)
	}

	return result, nil
}

func dataURL(contentType string, data []byte) string {
	return fmt.Sprintf("data:%s;base64,%s", contentType, base64.StdEncoding.EncodeToString(data))
}

const sellerScoringInstruction = "You are a grocery freshness and quality assessor. Analyze the uploaded product or produce image and return JSON only. " +
	"Estimate visible item freshness and quality on a 0 to 10 scale, where higher means fresher, less damaged, safer-looking, and more consistent with what a buyer should expect today. " +
	"Set category to one of these exact canonical snake_case values: vegetables, fruit, meat, seafood, fresh_produce, dairy, dry_goods, other (or not_food if the image does not show food). " +
	"Set confidence to a value between 0 and 1."

type openAIResponseRequest struct {
	Model string            `json:"model"`
	Input []openAIInputItem `json:"input"`
	Text  openAITextConfig  `json:"text"`
}

type openAIInputItem struct {
	Role    string              `json:"role"`
	Content []openAIContentItem `json:"content"`
}

type openAIContentItem struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type openAITextConfig struct {
	Format openAIFormat `json:"format"`
}

type openAIFormat struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Strict      bool           `json:"strict"`
	Schema      map[string]any `json:"schema"`
}

type openAIResponse struct {
	OutputText string             `json:"output_text"`
	Output     []openAIOutputItem `json:"output"`
}

type openAIOutputItem struct {
	Type    string              `json:"type"`
	Content []openAIContentItem `json:"content"`
}

func (r openAIResponse) extractOutputText() string {
	if text := strings.TrimSpace(r.OutputText); text != "" {
		return text
	}
	for _, item := range r.Output {
		for _, content := range item.Content {
			if (content.Type == "output_text" || content.Type == "text") && strings.TrimSpace(content.Text) != "" {
				return strings.TrimSpace(content.Text)
			}
		}
	}
	return ""
}

// providerErrorFor maps an OpenAI HTTP status onto the vision service's own
// error vocabulary, which the API layer turns into a status the app can act on.
func providerErrorFor(status int) error {
	switch {
	case status == http.StatusBadRequest, status == http.StatusUnprocessableEntity, status == http.StatusRequestEntityTooLarge:
		// The image itself was refused; a different photo may work.
		return visionservice.ErrInvalidImage
	case status == http.StatusUnauthorized, status == http.StatusForbidden,
		status == http.StatusTooManyRequests, status >= http.StatusInternalServerError:
		return visionservice.ErrProviderUnavailable
	default:
		return visionservice.ErrProviderUnavailable
	}
}
