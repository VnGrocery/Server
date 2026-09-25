package vision

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	visionservice "vngrocery/internal/service/vision"
)

// solidPNG builds an encoded image of one colour, which is all the estimator
// needs: it reads a colour distribution, and a synthetic one is easier to
// reason about than a photo checked into the repo.
func solidPNG(t *testing.T, width, height int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func scoreImage(t *testing.T, data []byte, contentType string) visionservice.ScoreResult {
	t.Helper()
	result, err := NewEstimator().ScoreImage(context.Background(), visionservice.ImagePayload{
		Data:        data,
		ContentType: contentType,
	})
	if err != nil {
		t.Fatalf("ScoreImage: %v", err)
	}
	return result
}

// The one check that matters: vivid produce must outscore browned produce.
// If this inverts, the estimator is worse than no estimator - it would dispute
// honest reports and verify dishonest ones.
func TestEstimatorRanksVividAboveBrown(t *testing.T) {
	vivid := scoreImage(t, solidPNG(t, 64, 64, color.RGBA{R: 40, G: 200, B: 60, A: 255}), "image/png")
	brown := scoreImage(t, solidPNG(t, 64, 64, color.RGBA{R: 120, G: 85, B: 45, A: 255}), "image/png")

	if vivid.Score <= brown.Score {
		t.Fatalf("vivid produce scored %.1f, browned produce scored %.1f: want vivid higher", vivid.Score, brown.Score)
	}
	if vivid.Score > 10 || brown.Score < 0 {
		t.Fatalf("scores outside the 0-10 scale: vivid=%.1f brown=%.1f", vivid.Score, brown.Score)
	}
	if vivid.Confidence >= 1 {
		t.Fatalf("confidence %.2f must stay below 1: a colour heuristic cannot be certain", vivid.Confidence)
	}
	if vivid.Category == brown.Category {
		t.Fatalf("both images landed in category %q", vivid.Category)
	}
}

// A featureless grey photo says nothing about freshness, so it has to land
// mid-scale. Scoring it low would fail honest sellers who photographed badly.
func TestEstimatorGivesUninformativeImageMidScale(t *testing.T) {
	result := scoreImage(t, solidPNG(t, 64, 64, color.RGBA{R: 128, G: 128, B: 128, A: 255}), "image/png")
	if result.Score < 4 || result.Score > 6 {
		t.Fatalf("flat grey scored %.1f, want mid-scale", result.Score)
	}
}

func TestEstimatorRejectsUndecodableImage(t *testing.T) {
	_, err := NewEstimator().ScoreImage(context.Background(), visionservice.ImagePayload{
		Data:        []byte("RIFF....WEBPVP8 "),
		ContentType: "image/webp",
	})
	if err == nil {
		t.Fatal("want an error for an undecodable image, got nil")
	}
}
