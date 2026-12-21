package gym

import (
	"fmt"
	"image"
	"math"
)

// Observation describes two symmetric bright outlines crossing the center row.
// A single scanline cannot establish that the outlines really are hexagons;
// callers must explicitly arm this module only for a calibrated gym QTE.
type Observation struct {
	Target, Moving float64
	Fallback       bool
}

func scaled(c Config, width int) Config {
	factor := math.Max(1, float64(width)/481)
	c.SymmetryPX *= factor
	c.ResidualPX *= factor
	return c
}

func Detect(img image.Image, cfg Config) (Observation, error) {
	if err := cfg.Validate(); err != nil {
		return Observation{}, err
	}
	if img == nil {
		return Observation{}, fmt.Errorf("gym: missing frame")
	}
	b := img.Bounds()
	cfg = scaled(cfg, b.Dx())
	cx := b.Min.X + int(math.Round(cfg.CenterX*float64(b.Dx()-1)))
	cy := b.Min.Y + int(math.Round(cfg.CenterY*float64(b.Dy()-1)))
	lo := int(math.Ceil(cfg.MinRadius * float64(b.Dx())))
	hi := int(math.Floor(cfg.MaxRadius * float64(b.Dx())))
	if lo < 2 || hi-lo < 6 || cx-hi < b.Min.X || cx+hi >= b.Max.X || cy-1 < b.Min.Y || cy+1 >= b.Max.Y {
		return Observation{}, fmt.Errorf("gym: scanline outside calibrated ROI")
	}
	for _, half := range []int{0, 1} {
		left := scanPeaks(img, cx, cy, -1, lo, hi, half, cfg.Contrast)
		right := scanPeaks(img, cx, cy, 1, lo, hi, half, cfg.Contrast)
		if len(left) != 2 || len(right) != 2 {
			continue
		}
		if math.Abs(left[0]-right[0]) > cfg.SymmetryPX || math.Abs(left[1]-right[1]) > cfg.SymmetryPX {
			continue
		}
		o := Observation{Target: (left[0] + right[0]) / 2, Moving: (left[1] + right[1]) / 2, Fallback: half == 1}
		if o.Moving-o.Target > 3*math.Max(1, float64(b.Dx())/481) {
			return o, nil
		}
	}
	return Observation{}, fmt.Errorf("gym: missing, ambiguous or asymmetric outlines")
}

func scanPeaks(img image.Image, cx, cy, direction, lo, hi, half int, contrast float64) []float64 {
	values := make([]float64, hi-lo+1)
	minV, maxV := 255.0, 0.0
	for i := range values {
		x := cx + direction*(lo+i)
		for dy := -half; dy <= half; dy++ {
			r, g, b, _ := img.At(x, cy+dy).RGBA()
			values[i] += (.299*float64(r) + .587*float64(g) + .114*float64(b)) / 257
		}
		values[i] /= float64(2*half + 1)
		minV = math.Min(minV, values[i])
		maxV = math.Max(maxV, values[i])
	}
	if maxV-minV < contrast {
		return nil
	}
	threshold := minV + (maxV-minV)*.55
	var peaks []float64
	for i := 0; i < len(values); {
		if values[i] < threshold {
			i++
			continue
		}
		start := i
		for i < len(values) && values[i] >= threshold {
			i++
		}
		// Reject clipping and wide plateaus instead of interpreting them as edges.
		if start == 0 || i == len(values) || i-start > 8*max(1, (img.Bounds().Dx()+240)/481) {
			return nil
		}
		peaks = append(peaks, float64(lo)+float64(start+i-1)/2)
	}
	return peaks
}
