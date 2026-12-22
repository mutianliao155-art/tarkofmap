package gym

import "image"

// StripTone 统计一条健身房条带里「命中绿」和「落空红」的像素数。
// 判据与 _probe/gym_colors3.py 一致：G 明显高于 R 且够亮算绿，R 明显高于 G 且够亮算红。
// 只给正式路径点击后的结果回读用（不再落盘 PNG），点完约 70ms 时颜色已出现。
func StripTone(img image.Image) (green, red int) {
	if img == nil {
		return 0, 0
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, _, _ := img.At(x, y).RGBA()
			R, G := int(r>>8), int(g>>8)
			switch {
			case G > R+10 && G > 55:
				green++
			case R > G+10 && R > 55:
				red++
			}
		}
	}
	return green, red
}
