package phone

import (
	"reflect"
	"sync"
	"testing"
)

func TestDebtClauseQuantityBounds(t *testing.T) {
	for _, tc := range []struct {
		s string
		n int
	}{{"距离50米内，放置两枚", 2}, {"击杀10个；取得50份", 50}, {"交付51件", 1}, {"交付0件", 1}, {"x 3", 3}, {"；、", 1}} {
		if got := countIn(tc.s); got != tc.n {
			t.Errorf("%q: got %d want %d", tc.s, got, tc.n)
		}
	}
}
func TestDebtGuideReadersDuringReplacement(t *testing.T) {
	t.Cleanup(ResetGuideImages)
	a, b := map[string]bool{"a.jpg": true}, map[string]bool{"b.jpg": true}
	SetGuideImageCacheForTest(a)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 150; j++ {
				out := GuideImgs([]string{"https://offline.invalid/a.jpg?v=2"})
				if len(out) != 0 && !reflect.DeepEqual(out, []string{"../guide-images/a.jpg"}) {
					t.Errorf("invalid result %q", out)
					return
				}
			}
		}()
	}
	close(start)
	for j := 0; j < 150; j++ {
		SetGuideImageCacheForTest(b)
		SetGuideImageCacheForTest(a)
	}
	wg.Wait()
	got := GuideImgs([]string{"missing.jpg", "/a.jpg#anchor"})
	if !reflect.DeepEqual(got, []string{"../guide-images/a.jpg"}) {
		t.Fatal(got)
	}
}
