package gym

import (
	"image"
	"image/color"
	"testing"
)

func TestStripToneCountsGreenAndRed(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			switch x {
			case 0:
				img.Set(x, y, color.RGBA{60, 160, 70, 255}) // 绿
			case 1:
				img.Set(x, y, color.RGBA{170, 60, 55, 255}) // 红
			case 2:
				img.Set(x, y, color.RGBA{30, 30, 30, 255}) // 暗灰：不算
			case 3:
				img.Set(x, y, color.RGBA{200, 200, 200, 255}) // 亮白：不算
			}
		}
	}
	g, r := StripTone(img)
	if g != 4 || r != 4 {
		t.Fatalf("StripTone = (%d,%d), want (4,4)", g, r)
	}
	if g, r := StripTone(nil); g != 0 || r != 0 {
		t.Fatalf("StripTone(nil) = (%d,%d), want (0,0)", g, r)
	}
}
