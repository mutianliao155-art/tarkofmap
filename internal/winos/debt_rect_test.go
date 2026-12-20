//go:build windows

package winos

import "testing"

// No HWND: check fixed-point and actual visible pixels instead of asserting
// the implementation's internal min/max formula.
func TestDebtMultiMonitorVisibleAndIdempotent(t *testing.T) {
	for _, vx := range []int{-1920, 0, 1920} {
		for _, vy := range []int{-1080, 0} {
			for _, w := range []int{1, 17, 64, 600, 4000} {
				for _, h := range []int{1, 65, 900} {
					for _, x := range []int{-9999, 0, 4111} {
						for _, y := range []int{-3000, 50, 6000} {
							a, b := ClampMiniRect(x, y, w, h, vx, vy, 1920, 1080)
							c, d := ClampMiniRect(a, b, w, h, vx, vy, 1920, 1080)
							visibleW := min(a+w, vx+1920) - max(a, vx)
							visibleH := min(b+h, vy+1080) - max(b, vy)
							if a != c || b != d || visibleW < min(w, miniClampKeep) || visibleH < min(h, miniClampKeep) {
								t.Fatalf("desktop=(%d,%d) rect=(%d,%d,%d,%d) visible=%dx%d fixed=(%d,%d)", vx, vy, a, b, w, h, visibleW, visibleH, c, d)
							}
						}
					}
				}
			}
		}
	}
}
