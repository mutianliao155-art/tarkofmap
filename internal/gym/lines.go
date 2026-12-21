package gym

import (
	"fmt"
	"image"
	"math"
)

// Layout 是标定后的屏幕坐标：ROI 是要截取的扫描条带，Click 是落到游戏里的左键位置。
type Layout struct {
	ROI   image.Rectangle
	Click image.Point
}

// LayoutFor 按游戏客户区的屏幕矩形算出扫描条带。
//
// 几何全部按客户区高度缩放、以客户区水平中心为轴（TarkBot 的 REP_ROI_FRACTIONS
// 换算到 3440x1440 后是 x 1773..2041、y 1044..1107；实拍帧上固定内边框右边位于
// 1859..1881、外环右边 1914..1918，都落在这条带里）。
// ROI 用半开区间：Min 含、Max 不含。
func LayoutFor(client image.Rectangle, c Config) Layout {
	h := float64(client.Dy())
	cx := float64(client.Min.X) + float64(client.Dx())*0.5
	top := float64(client.Min.Y)
	x0 := int(math.Round(cx + c.StripLeft*h))
	x1 := int(math.Round(cx + c.StripRight*h))
	y0 := int(math.Round(top + c.StripTop*h))
	y1 := int(math.Round(top + c.StripBottom*h))
	if x1 <= x0 {
		x1 = x0 + 1
	}
	if y1 <= y0 {
		y1 = y0 + 1
	}
	roi := image.Rect(x0, y0, x1+1, y1+1)
	click := image.Pt(x0+(x1-x0+1)/2, y0+(y1-y0+1)/2)
	return Layout{ROI: roi, Click: click}
}

// Reading 是一次条带读取结果。坐标是条带图内的列号（相对 ROI 左缘）。
type Reading struct {
	Target  float64 // 最左亮线（固定内六边形的右边）的亮度加权中心列
	Moving  float64 // 最右亮线（收拢中的外环右边）的亮度加权中心列
	TargetW float64 // 左线宽度（列）
	MovingW float64 // 右线宽度（列）
	Gap     float64 // Moving - Target：两条边中心的距离，归零即碰线
	Touch   float64 // 两线边沿相碰时的中心距 = (TargetW + MovingW) / 2
	Merged  bool    // 只有一条亮线（边已并合，或画面里只有一条边）
}

type litRun struct {
	first, last int     // 含端列号（条带图内）
	centre      float64 // 亮度加权中心列
	width       float64
}

// DetectLines 读出条带里右侧两条竖直亮线的位置。
//
// 这是 TarkBot app/interact/gym.py read_lines 的移植：
//  1. 每列取该列最亮像素的亮度（三行取 max，不用均值——亮度被行数稀释）；
//  2. 超过阈值的连续亮列组成一段（太窄的当噪点丢掉，触到条带边缘或太宽的当画面干扰丢掉）；
//  3. 每段按 (亮度 - 阈值) 加权求中心列；
//  4. 最左一段中心是固定内六边形的右边（target），最右一段中心是外环右边（moving），
//     Gap = moving - target；两段边沿相碰时的中心距 Touch = (wTarget + wMoving) / 2；
//     只有一段时视为已并合（Merged）。
//
// 返回 error 表示这一帧读不出两条线（不是可用的收拢过程）。
func DetectLines(img image.Image, c Config, clientHeight int) (Reading, error) {
	if img == nil {
		return Reading{}, fmt.Errorf("gym: 空画面")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 6 || h < 1 {
		return Reading{}, fmt.Errorf("gym: 条带太小（%dx%d）", w, h)
	}
	if clientHeight <= 0 {
		return Reading{}, fmt.Errorf("gym: 客户区高度无效")
	}
	scale := float64(clientHeight) / 1080.0
	if scale < 0.2 {
		scale = 0.2
	}
	minCols := int(math.Round(c.MinWidth * scale))
	if minCols < 1 {
		minCols = 1
	}
	maxCols := int(math.Round(c.MaxWidth * float64(clientHeight)))
	if maxCols < minCols {
		maxCols = minCols
	}

	// 每列最亮亮度（0..255）。
	prof := make([]float64, w)
	for x := 0; x < w; x++ {
		m := 0.0
		for y := 0; y < h; y++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			l := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 257.0
			if l > m {
				m = l
			}
		}
		prof[x] = m
	}

	var runs []litRun
	edgeHit := false
	start := -1
	closeRun := func(end int) {
		weight, cols := 0.0, 0.0
		for i := start; i <= end; i++ {
			wi := prof[i] - c.Threshold
			if wi <= 0 {
				continue
			}
			weight += wi
			cols += float64(i) * wi
		}
		width := float64(end - start + 1)
		if weight <= 0 {
			return
		}
		runs = append(runs, litRun{first: start, last: end, centre: cols / weight, width: width})
	}
	for x := 0; x <= w; x++ {
		lit := x < w && prof[x] > c.Threshold
		if lit && start < 0 {
			start = x
			continue
		}
		if lit {
			continue
		}
		if start >= 0 {
			// 一段结束：[start, x-1]
			switch {
			case start == 0 || x-1 == w-1:
				edgeHit = true // 亮线被条带边缘截断，位置不可信
			case x-start > maxCols:
				edgeHit = true // 大片亮背景，不是六边形边线
			case x-start >= minCols:
				closeRun(x - 1)
			}
			start = -1
		}
	}
	if edgeHit && len(runs) < 2 {
		return Reading{}, fmt.Errorf("gym: 条带边缘截断或亮区过宽")
	}
	if len(runs) == 0 {
		return Reading{}, fmt.Errorf("gym: 条带内没有亮线")
	}
	if len(runs) == 1 {
		r := runs[0]
		return Reading{Target: r.centre, Moving: r.centre, TargetW: r.width, MovingW: r.width, Gap: 0, Touch: 0, Merged: true}, nil
	}
	left, right := runs[0], runs[len(runs)-1]
	if right.centre <= left.centre {
		return Reading{}, fmt.Errorf("gym: 两条线次序异常")
	}
	return Reading{
		Target:  left.centre,
		Moving:  right.centre,
		TargetW: left.width,
		MovingW: right.width,
		Gap:     right.centre - left.centre,
		Touch:   (left.width + right.width) / 2,
	}, nil
}
