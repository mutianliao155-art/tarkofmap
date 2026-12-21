package gym

import (
	"math"
	"time"
)

type sample struct {
	at             time.Time
	moving, target float64
}

type predictor struct{ samples []sample }

// fit smooths quantization by fitting up to eight timestamped observations.
// It rejects expansion, a moving target, excessive gaps and nonlinear motion.
func (p *predictor) add(at time.Time, o Observation, c Config) (time.Time, bool) {
	cur := sample{at, o.Moving, o.Target}
	if len(p.samples) > 0 {
		last := p.samples[len(p.samples)-1]
		if !at.After(last.at) || at.Sub(last.at) > c.MaxGap || o.Moving > last.moving+c.ResidualPX {
			// Retain the current valid observation as the start of a fresh trajectory.
			p.samples = []sample{cur}
			return time.Time{}, false
		}
	}
	p.samples = append(p.samples, cur)
	if len(p.samples) > 8 {
		p.samples = p.samples[len(p.samples)-8:]
	}
	if len(p.samples) < 4 || at.Sub(p.samples[0].at) < 40*time.Millisecond {
		return time.Time{}, false
	}
	var mx, my, target float64
	for _, s := range p.samples {
		mx += s.at.Sub(at).Seconds()
		my += s.moving
		target += s.target
	}
	n := float64(len(p.samples))
	mx /= n
	my /= n
	target /= n
	var xx, xy float64
	for _, s := range p.samples {
		x := s.at.Sub(at).Seconds() - mx
		xx += x * x
		xy += x * (s.moving - my)
		if math.Abs(s.target-target) > c.ResidualPX {
			p.samples = []sample{cur}
			return time.Time{}, false
		}
	}
	if xx <= 0 {
		return time.Time{}, false
	}
	v := xy / xx
	if v >= -c.ResidualPX/1.5 {
		return time.Time{}, false
	}
	intercept := my - v*mx
	for _, s := range p.samples {
		if math.Abs(s.moving-(intercept+v*s.at.Sub(at).Seconds())) > c.ResidualPX {
			p.samples = []sample{cur}
			return time.Time{}, false
		}
	}
	seconds := (target - intercept) / v
	if !finite(seconds) || seconds <= 0 || seconds > c.MaxHorizon.Seconds() {
		return time.Time{}, false
	}
	return at.Add(time.Duration(seconds * float64(time.Second))), true
}
