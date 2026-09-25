package vision

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"math"

	// Registered for their decoders only. Without these three imports
	// image.Decode recognises no formats at all and every photo fails.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	visionservice "vngrocery/internal/service/vision"
)

// EstimatorProviderName is what this provider is called in config.
//
// Deliberately not "ai": what follows is arithmetic over pixel colours, and
// calling it AI on a screen a shopper reads would claim a judgement the code
// does not make.
const EstimatorProviderName = "heuristic"

// Estimator scores produce photos by measuring colour and edge detail.
//
// It exists because the freshness review queue has to be able to disagree with
// a reporter, and disagreement needs a second opinion actually computed from
// the image. The alternative on a stack with no model key - returning a fixed
// number - would put a score on screen that rests on nothing.
//
// What it measures, and what that is worth:
//
//   - Vividness. Produce loses saturation as it wilts, so the share of strongly
//     coloured pixels tracks freshness for leafy greens and most fruit.
//   - Browning. Oxidised and bruised produce moves into a dull orange-brown
//     band; that share is subtracted.
//   - Edge detail, used for confidence only, never for the score. A blurred
//     photo is weak evidence, not evidence of stale produce.
//
// ponytail: two known ceilings. Naturally pale produce - white radish, garlic,
// bean sprouts, most fish - reads as low-vividness and scores mid-scale
// whatever its condition. And an underexposed photo of sound warm-toned
// produce falls inside the browning band, so it scores low for being badly lit.
// The tolerance check in the review worker is what keeps either from doing
// harm: a wrong estimate disagrees with the reporter and the report is disputed
// for a human to look at rather than silently scored. Upgrade path is a trained
// model behind the same Provider interface; nothing outside this file changes.
type Estimator struct {
	// maxSamples caps how many pixels are examined. A 12-megapixel photo does
	// not need every pixel to establish a colour distribution, and the review
	// worker runs this over a batch at a time.
	maxSamples int
}

func NewEstimator() *Estimator {
	return &Estimator{maxSamples: 40000}
}

func (e *Estimator) ScoreImage(ctx context.Context, payload visionservice.ImagePayload) (visionservice.ScoreResult, error) {
	if err := ctx.Err(); err != nil {
		return visionservice.ScoreResult{}, err
	}
	if len(payload.Data) == 0 {
		return visionservice.ScoreResult{}, fmt.Errorf("%w: empty image", visionservice.ErrInvalidImage)
	}

	img, _, err := image.Decode(bytes.NewReader(payload.Data))
	if err != nil {
		// The content type is named because webp passes the upload check but has
		// no stdlib decoder: an operator seeing this needs to know the format
		// was the problem, not the photo.
		return visionservice.ScoreResult{}, fmt.Errorf("%w: cannot decode %s image: %v", visionservice.ErrInvalidImage, payload.ContentType, err)
	}

	stats, err := e.sample(img)
	if err != nil {
		return visionservice.ScoreResult{}, err
	}

	return visionservice.ScoreResult{
		Score:      stats.score(),
		Category:   stats.category(),
		Confidence: stats.confidence(),
	}, nil
}

// pixelStats is what one pass over the sampled pixels produced.
type pixelStats struct {
	samples int

	// vivid and brown are counts, turned into shares by score(). Counting
	// rather than accumulating a running mean keeps the pass integer-only.
	vivid int
	brown int

	// gradientSum accumulates absolute luminance differences between
	// horizontally adjacent samples - a cheap stand-in for edge detail.
	gradientSum  float64
	gradientPair int

	width  int
	height int
}

// sample walks the image on a stride that keeps the total near maxSamples.
func (e *Estimator) sample(img image.Image) (pixelStats, error) {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return pixelStats{}, fmt.Errorf("%w: image has no pixels", visionservice.ErrInvalidImage)
	}

	maxSamples := e.maxSamples
	if maxSamples <= 0 {
		maxSamples = 40000
	}
	stride := 1
	if total := width * height; total > maxSamples {
		// Square root because the stride applies on both axes.
		stride = int(math.Sqrt(float64(total) / float64(maxSamples)))
		if stride < 1 {
			stride = 1
		}
	}

	stats := pixelStats{width: width, height: height}
	for y := bounds.Min.Y; y < bounds.Max.Y; y += stride {
		previousLuma := -1.0
		for x := bounds.Min.X; x < bounds.Max.X; x += stride {
			r, g, b := rgb8(img.At(x, y))
			hue, saturation, value := rgbToHSV(r, g, b)
			stats.samples++

			// Browning is tested before vividness because it is the narrower
			// band and the two overlap: oxidised flesh keeps a high saturation
			// and only loses brightness, so a darkened orange satisfies the
			// vivid test as well. Checking vivid first would score rot as fresh.
			switch {
			case value < 0.10:
				// Near-black counts as browning: rot and shadowed spoilage both
				// land here, and treating it as neutral would let a photo of
				// darkened produce come out mid-scale.
				stats.brown++
			case hue >= 10 && hue <= 55 && saturation >= 0.15 && value < 0.62:
				stats.brown++
			case saturation >= 0.35 && value >= 0.25:
				stats.vivid++
			}

			luma := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
			if previousLuma >= 0 {
				stats.gradientSum += math.Abs(luma - previousLuma)
				stats.gradientPair++
			}
			previousLuma = luma
		}
	}
	if stats.samples == 0 {
		return pixelStats{}, fmt.Errorf("%w: image produced no samples", visionservice.ErrInvalidImage)
	}
	return stats, nil
}

// score maps the colour shares onto the 0-10 scale the rest of the system uses.
//
// Centred at 5 rather than at 0: an image with neither vivid nor browning
// pixels is uninformative, and the honest answer to "how fresh" from an
// uninformative photo is the middle of the scale, not the bottom.
func (s pixelStats) score() float64 {
	vividShare := float64(s.vivid) / float64(s.samples)
	brownShare := float64(s.brown) / float64(s.samples)
	raw := 0.5 + 0.6*(vividShare-brownShare)
	return round1(clamp(raw, 0, 1) * 10)
}

// confidence comes from edge detail and pixel count, never from the score.
//
// Capped below 1: a colour heuristic should never report near-certainty, and a
// caller comparing providers has to be able to see this one is the weaker
// witness.
func (s pixelStats) confidence() float64 {
	sharpness := 0.0
	if s.gradientPair > 0 {
		sharpness = s.gradientSum / float64(s.gradientPair)
	}
	// 12 levels of mean adjacent-pixel difference is roughly where a handheld
	// photo of produce stops looking soft; beyond it, more detail adds nothing.
	detail := clamp(sharpness/12, 0, 1)

	// A thumbnail carries less evidence than a full photo whatever its
	// sharpness, so resolution gates the result as well.
	resolution := clamp(float64(s.width*s.height)/(640*480), 0, 1)

	return round2(clamp(0.2+0.5*detail+0.2*resolution, 0, 0.9))
}

// category is a snake_case label, prefixed so a reader can tell at a glance
// that the value came from the estimator rather than from a model.
func (s pixelStats) category() string {
	switch score := s.score(); {
	case score >= 7:
		return "estimated_vivid_produce"
	case score >= 4:
		return "estimated_mixed_produce"
	default:
		return "estimated_dull_produce"
	}
}

func rgb8(c color.Color) (uint8, uint8, uint8) {
	// color.Color returns 16-bit alpha-premultiplied values; >>8 puts them back
	// in the 0-255 range the HSV conversion expects.
	r, g, b, _ := c.RGBA()
	return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)
}

// rgbToHSV returns hue in degrees (0-360), saturation and value in 0-1.
func rgbToHSV(r, g, b uint8) (float64, float64, float64) {
	rf := float64(r) / 255
	gf := float64(g) / 255
	bf := float64(b) / 255

	max := math.Max(rf, math.Max(gf, bf))
	min := math.Min(rf, math.Min(gf, bf))
	delta := max - min

	value := max
	saturation := 0.0
	if max > 0 {
		saturation = delta / max
	}

	hue := 0.0
	switch {
	case delta == 0:
		// Grey has no hue; 0 is a placeholder the brown test cannot match
		// because that test also requires saturation above 0.15.
		hue = 0
	case max == rf:
		hue = 60 * math.Mod((gf-bf)/delta, 6)
	case max == gf:
		hue = 60 * (((bf - rf) / delta) + 2)
	default:
		hue = 60 * (((rf - gf) / delta) + 4)
	}
	if hue < 0 {
		hue += 360
	}
	return hue, saturation, value
}

func clamp(value, low, high float64) float64 {
	return math.Min(high, math.Max(low, value))
}

func round1(value float64) float64 {
	return math.Round(value*10) / 10
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}
