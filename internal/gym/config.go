// Package gym provides read-only visual timing analysis. It never generates game input.
package gym

import (
	"fmt"
	"math"
	"time"
)

// Config uses coordinates relative to the captured client-area ROI.
// Start with DefaultConfig, then calibrate the center and radius limits.
type Config struct {
	CenterX, CenterY                               float64
	MinRadius, MaxRadius                           float64
	Contrast                                       float64
	SymmetryPX, ResidualPX                         float64
	ReactionLead, OutputLatency                    time.Duration
	MaxFrameAge, MaxGap, MaxHorizon, LateTolerance time.Duration
}

func DefaultConfig() Config {
	return Config{
		CenterX: .5, CenterY: .5, MinRadius: .04, MaxRadius: .45,
		Contrast: 24, SymmetryPX: 2, ResidualPX: 1.5,
		ReactionLead: 150 * time.Millisecond,
		MaxFrameAge:  80 * time.Millisecond, MaxGap: 100 * time.Millisecond,
		MaxHorizon: 2 * time.Second, LateTolerance: 25 * time.Millisecond,
	}
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

func (c Config) Validate() error {
	for _, v := range []float64{c.CenterX, c.CenterY, c.MinRadius, c.MaxRadius, c.Contrast, c.SymmetryPX, c.ResidualPX} {
		if !finite(v) {
			return fmt.Errorf("gym: non-finite calibration")
		}
	}
	if c.CenterX <= 0 || c.CenterX >= 1 || c.CenterY <= 0 || c.CenterY >= 1 ||
		c.MinRadius <= 0 || c.MaxRadius <= c.MinRadius || c.MaxRadius >= .5 ||
		c.CenterX-c.MaxRadius < 0 || c.CenterX+c.MaxRadius > 1 ||
		c.Contrast <= 0 || c.Contrast > 255 || c.SymmetryPX <= 0 || c.ResidualPX <= 0 {
		return fmt.Errorf("gym: invalid calibration")
	}
	if c.ReactionLead < 0 || c.ReactionLead > time.Second || c.OutputLatency < 0 || c.OutputLatency > time.Second ||
		c.MaxFrameAge <= 0 || c.MaxFrameAge > time.Second || c.MaxGap <= 0 || c.MaxGap > time.Second ||
		c.MaxHorizon <= 0 || c.MaxHorizon > 5*time.Second || c.LateTolerance < 0 || c.LateTolerance > 50*time.Millisecond {
		return fmt.Errorf("gym: invalid timing configuration")
	}
	return nil
}

// parseGymArgs parses optional --gym CLI arguments into a reaction lead duration.
func parseGymArgs(args []string) (time.Duration, error) {
	if len(args) > 1 {
		return 0, fmt.Errorf("用法 --gym [150ms]")
	}
	if len(args) == 0 {
		return DefaultConfig().ReactionLead, nil
	}
	lead, err := time.ParseDuration(args[0])
	if err != nil {
		return 0, err
	}
	return lead, nil
}
