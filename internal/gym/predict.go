package gym

import (
	"math"
	"time"
)

// 以下容差均以 1080p 下的像素/速度计，调用时乘 scale（客户区高度 / 1080）。
const (
	predictMinSamples  = 3
	predictMinSpan     = 25 * time.Millisecond
	predictTargetDrift = 2.5    // 固定内边框中心列在窗口内允许的最大漂移（px@1080p）
	predictResidual    = 2.0    // 各点间距相对直线的最大残差（px@1080p）
	predictMinSpeed    = 15.0   // 外环收拢速度下限（px/s@1080p），更慢当没在动
	predictMaxSpeed    = 5000.0 // 上限：超过当画面跳变
)

type trackSample struct {
	at     time.Time
	gap    float64
	target float64
	touch  float64
}

type forecast struct {
	contact time.Time // 预测两条边中心重合（gap=0）的时刻
	touchAt time.Time // 预测外环边沿碰到固定内边外沿（gap=Touch）的时刻
	speed   float64   // 拟合得到的外环收拢速度（像素/秒）
}

type predictor struct {
	samples []trackSample
}

func (p *predictor) reset() { p.samples = p.samples[:0] }

// add 追加一次读数，并在轨迹稳定收敛时给出碰线时刻的预测。
//
// 规则（参照 TarkBot gym_bot.py 的 (captured_at, gap) 滑窗 + 线性预测）：
//   - 读数时刻用抓帧完成的时刻（像素就是那一刻的屏幕；用抓帧开始时刻会系统性偏早）；
//   - 时间倒退 / 间隔超过 MaxGap / 固定内边中心跑位 / gap 反而变大(回弹或新一轮) → 重新起轨；
//   - 单条亮线（已并合）→ 清空轨迹，没有预测就不点；
//   - 至少 3 条读数、跨度 ≥25ms；内边中心稳定；gap 近似线性下降；
//   - 速度 v = (最老 gap - 最新 gap) / 跨度；各点残差不超过 2px(1080p)；
//   - 碰线时刻 contact = 最新读数时刻 + gap / v；需落在 (0, MaxHorizon] 内。
func (p *predictor) add(at time.Time, r Reading, c Config, scale float64) (forecast, bool) {
	if scale <= 0 {
		scale = 1
	}
	if r.Merged {
		p.reset()
		return forecast{}, false
	}
	if len(p.samples) > 0 {
		last := p.samples[len(p.samples)-1]
		dt := at.Sub(last.at)
		if dt <= 0 || dt > c.MaxGap ||
			math.Abs(r.Target-last.target) > predictTargetDrift*scale ||
			r.Gap > last.gap+predictResidual*scale {
			p.reset()
		}
	}
	p.samples = append(p.samples, trackSample{at: at, gap: r.Gap, target: r.Target, touch: r.Touch})
	if n := len(p.samples); n > c.Samples {
		p.samples = append(p.samples[:0], p.samples[n-c.Samples:]...)
	}
	if len(p.samples) < predictMinSamples {
		return forecast{}, false
	}
	first := p.samples[0]
	last := p.samples[len(p.samples)-1]
	span := last.at.Sub(first.at)
	if span < predictMinSpan {
		return forecast{}, false
	}
	for _, s := range p.samples {
		if math.Abs(s.target-last.target) > predictTargetDrift*scale {
			return forecast{}, false
		}
	}
	v := (first.gap - last.gap) / span.Seconds()
	if !(v >= predictMinSpeed*scale && v <= predictMaxSpeed*scale) {
		return forecast{}, false
	}
	for _, s := range p.samples {
		predicted := last.gap + v*last.at.Sub(s.at).Seconds()
		if math.Abs(s.gap-predicted) > predictResidual*scale {
			return forecast{}, false
		}
	}
	ttc := last.gap / v // 秒
	if !(ttc > 0) || !finite(ttc) {
		return forecast{}, false
	}
	if time.Duration(ttc*float64(time.Second)) > c.MaxHorizon {
		return forecast{}, false
	}
	contact := last.at.Add(time.Duration(ttc * float64(time.Second)))
	// 边沿相碰时刻（gap 降到 Touch）：两条线从这一刻起视觉上并成一段，
	// 之后再读就只有一条线（Merged）→ 轨迹会被清空，所以「拍板」必须在这之前。
	ttcTouch := (last.gap - last.touch) / v
	touchAt := last.at.Add(time.Duration(ttcTouch * float64(time.Second)))
	return forecast{contact: contact, touchAt: touchAt, speed: v}, true
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
