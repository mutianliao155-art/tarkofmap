package gym

import (
	"errors"
	"fmt"
	"time"
)

// DefaultClickLead 是按下左键比「预测的中心线重合时刻（按抓帧完成时间计）」早多少毫秒。
//
// 2026-12-21 真实训练（3440x1440，12 拍）标定：当时是「按下立刻松开」，
// 抓帧滞后 + 游戏输入延迟合计约 40~48ms，45ms 提前量让前 10 拍命中。
//
// 2026-12-22 实机（按住 43ms 再松开，12 拍 10 中 2 败：#9、#11）复核：
//   - 按住之后游戏在下一帧就读到了按下状态，判定延迟缩到约 15~21ms（60Hz 一帧）；
//     45ms 提前量变成「早到」——宽目标带（容错 37~91ms）仍能中，窄带两拍
//     （wT=10/wM=3/v=208 与 wT=8/wM=3/v=265）判定时已越过中心约 5.4px / 3.2px 而出界。
//   - 去掉 dump 写盘抖动后（v1.3.25），按下时刻 ≈ Due，early ≈ lead；两轮反推的游戏判定点
//     在按下后约 15ms（14.5~15.4ms 重叠区），末拍允许偏差仅 ±3.2ms（1.0px / 313px/s），
//     故默认取 15ms 对准判定点；若把 hold 改回「立刻松开」，这里要重新标定。
const DefaultClickLead = 15 * time.Millisecond

// Config 是健身房自动点击的全部可调参数。
// 条带几何以「游戏客户区高度」为基准（1080p 标定后按高度缩放），
// 因此 1920x1080、2560x1440、3440x1440 无边框全屏用同一套数字。
type Config struct {
	// 扫描条带（相对游戏客户区）：
	//   StripLeft / StripRight  以客户区水平中心为原点、按高度计的比例（取右侧两条竖直边）
	//   StripTop / StripBottom  从客户区顶部起算、占高度的比例（只取边线竖直的那一段）
	// 数值来自 TarkBot app/interact/gym.py 的 REP_ROI_FRACTIONS (1000..1201)/1920 x (783..830)/1080，
	// 并在本机 3440x1440 实拍帧上复核过（见 README）。
	StripLeft   float64
	StripRight  float64
	StripTop    float64
	StripBottom float64

	Threshold float64 // 每列最亮亮度超过它才算亮线（0..255）
	MinWidth  float64 // 亮线最少列数（按 1080p 基准，随高度缩放），滤掉单列噪点
	MaxWidth  float64 // 亮线最大宽度（占高度比例），大片亮背景不算线

	ClickLead     time.Duration // 提前量：比预测的碰线时刻早多久按下左键
	Cooldown      time.Duration // 点击后忽略多久（一次重叠只点一下）
	CommitWindow  time.Duration // 距预测碰线还剩多久以内才「拍板」出手
	MaxFrameAge   time.Duration // 抓帧完成到送入引擎允许的最大延迟
	MaxGap        time.Duration // 相邻两次读数最大间隔，超过就清空轨迹
	MaxHorizon    time.Duration // 最远允许预测多久之后碰线
	LateTolerance time.Duration // 到达应点时刻后仍允许点下的迟到容差
	Samples       int           // 轨迹窗口长度（最近多少次读数参与拟合）
}

// DefaultConfig 返回 1080p 标定的默认值：
//   - 条带：x 相对中心 +40..+241（按高度 1080 计），y 783..830 → 覆盖 1920x1080 的
//     (1000..1201, 783..830)，即六边形右半边的两条竖直边；三条水平带取并集（每列最大值）。
//   - 阈值 100：实拍帧里固定内边框亮度约 190~220，外环收拢时约 150~200，背景大多 < 60。
//   - 提前量 45ms、冷却 500ms、拍板窗 60ms、轨迹窗口 12 条。
func DefaultConfig() Config {
	return Config{
		StripLeft:     40.0 / 1080.0,
		StripRight:    241.0 / 1080.0,
		StripTop:      783.0 / 1080.0,
		StripBottom:   830.0 / 1080.0,
		Threshold:     100,
		MinWidth:      2,
		MaxWidth:      0.06,
		ClickLead:     DefaultClickLead,
		Cooldown:      500 * time.Millisecond,
		CommitWindow:  60 * time.Millisecond,
		MaxFrameAge:   80 * time.Millisecond,
		MaxGap:        100 * time.Millisecond,
		MaxHorizon:    1500 * time.Millisecond,
		LateTolerance: 30 * time.Millisecond,
		Samples:       12,
	}
}

// Validate 拒绝不可能工作的参数组合，不会悄悄修正。
func (c Config) Validate() error {
	if c.StripLeft <= 0 || c.StripRight <= c.StripLeft || c.StripRight >= 0.5 {
		return errors.New("gym: 条带水平范围必须落在客户区中心右侧 (0, 0.5) 内")
	}
	if c.StripTop <= 0 || c.StripBottom <= c.StripTop || c.StripBottom >= 1 {
		return errors.New("gym: 条带竖直范围必须在客户区高度内且上小下大")
	}
	if c.Threshold <= 0 || c.Threshold >= 255 {
		return errors.New("gym: 亮度阈值必须在 (0, 255) 之间")
	}
	if c.MinWidth < 1 || c.MaxWidth <= 0 {
		return errors.New("gym: 亮线宽度范围必须为正")
	}
	if c.ClickLead < 0 || c.ClickLead > 500*time.Millisecond {
		return errors.New("gym: 点击提前量必须在 0 到 500ms 之间")
	}
	if c.Cooldown < 0 || c.Cooldown > 5*time.Second {
		return errors.New("gym: 点击冷却必须在 0 到 5s 之间")
	}
	if c.CommitWindow <= 0 || c.CommitWindow > 500*time.Millisecond {
		return errors.New("gym: 拍板窗口必须在 (0, 500ms] 之间")
	}
	if c.MaxFrameAge <= 0 || c.MaxFrameAge > time.Second {
		return errors.New("gym: 帧时效上限必须在 (0, 1s] 之间")
	}
	if c.MaxGap <= 0 || c.MaxGap > time.Second {
		return errors.New("gym: 读数间隔上限必须在 (0, 1s] 之间")
	}
	if c.MaxHorizon <= 0 || c.MaxHorizon > 5*time.Second {
		return errors.New("gym: 预测视界必须在 (0, 5s] 之间")
	}
	if c.LateTolerance < 0 || c.LateTolerance > 200*time.Millisecond {
		return errors.New("gym: 迟到容差必须在 0 到 200ms 之间")
	}
	if c.Samples < 3 || c.Samples > 64 {
		return errors.New("gym: 轨迹窗口必须在 3 到 64 条之间")
	}
	return nil
}

// ParseArgs 解析 --gym 之后的参数：空 = 默认提前量；一个参数 = Go duration（如 "20ms"）。
func ParseArgs(args []string) (time.Duration, error) {
	if len(args) == 0 {
		return DefaultClickLead, nil
	}
	if len(args) > 1 {
		return 0, errors.New("gym: 用法 --gym [20ms]")
	}
	d, err := time.ParseDuration(args[0])
	if err != nil || d < 0 || d > 500*time.Millisecond {
		return 0, fmt.Errorf("gym: 点击提前量需为 0..500ms 的时长（如 20ms）：%q", args[0])
	}
	return d, nil
}
