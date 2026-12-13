package mapstate

import (
	"strings"
	"testing"
	"time"
)

func shotName(ts time.Time, coords bool) string {
	base := ts.Format("2006-01-02[15-04]")
	if coords {
		return base + "_9.60, 2.64, 49.74_-0.10300, 0.80609, -0.14732, -0.56384_15.47 (0).png"
	}
	return base + "_6.30 (0).png"
}

func shotList(ts time.Time, coords bool) []ShotFile {
	return []ShotFile{{Name: shotName(ts, coords), Mod: ts}}
}

func TestFollowArmsOnlyFromFreshCoordShot(t *testing.T) {
	now := time.Now()
	var f FollowMachine
	f.Reset()

	// 旧截图（10 分钟前）不该拿来开局。
	if step := f.Observe(shotList(now.Add(-10*time.Minute), true), now, 5*time.Second, true); step != FollowIdle {
		t.Fatalf("stale shot step = %v", step)
	}
	if armed, _, _ := f.Snapshot(); armed {
		t.Fatal("armed from stale screenshot")
	}

	// 刚拍的带坐标截图 → 接管（这一步先不发）。
	if step := f.Observe(shotList(now, true), now, 5*time.Second, true); step != FollowIdle {
		t.Fatalf("fresh shot step = %v", step)
	}
	if armed, _, _ := f.Snapshot(); !armed {
		t.Fatal("not armed from fresh coord screenshot")
	}

	// 还没到间隔。
	if step := f.Observe(shotList(now, true), now.Add(2*time.Second), 5*time.Second, true); step != FollowIdle {
		t.Fatalf("early step = %v", step)
	}
	// 到间隔 → 发一张。
	if step := f.Observe(shotList(now, true), now.Add(6*time.Second), 5*time.Second, true); step != FollowPress {
		t.Fatalf("due step = %v", step)
	}
}

func TestFollowIgnoresCoordlessStartup(t *testing.T) {
	now := time.Now()
	var f FollowMachine
	f.Reset()
	for i := 0; i < 5; i++ {
		if step := f.Observe(shotList(now.Add(time.Duration(i)*time.Second), false), now.Add(time.Duration(i)*time.Second), 5*time.Second, true); step != FollowIdle {
			t.Fatalf("coordless step = %v", step)
		}
	}
	if armed, _, _ := f.Snapshot(); armed {
		t.Fatal("armed from coordless screenshot")
	}
}

func TestFollowNoPressWhenGameBehind(t *testing.T) {
	now := time.Now()
	var f FollowMachine
	f.Reset()
	f.Observe(shotList(now, true), now, 5*time.Second, true)
	for i := 1; i <= 10; i++ {
		at := now.Add(time.Duration(i) * 5 * time.Second)
		if step := f.Observe(shotList(now, true), at, 5*time.Second, false); step == FollowPress {
			t.Fatal("pressed while game not foreground")
		}
	}
}

func TestFollowStopsAfterThreeCoordless(t *testing.T) {
	now := time.Now()
	var f FollowMachine
	f.Reset()
	f.Observe(shotList(now, true), now, 5*time.Second, true) // 接管

	at := now
	for shot := 1; shot <= 3; shot++ {
		// 到点发一张
		at = at.Add(6 * time.Second)
		if step := f.Observe(shotList(now, true), at, 5*time.Second, true); step != FollowPress {
			t.Fatalf("shot %d step = %v", shot, step)
		}
		// 游戏写出了一张没有坐标的截图（已回藏身处/菜单）
		at = at.Add(2 * time.Second)
		coordless := shotList(now.Add(time.Duration(shot)*time.Minute), false)
		step := f.Observe(coordless, at, 5*time.Second, true)
		if shot < 3 {
			if step != FollowIdle {
				t.Fatalf("shot %d step = %v, want idle", shot, step)
			}
			if armed, misses, _ := f.Snapshot(); !armed || misses != shot {
				t.Fatalf("shot %d armed=%v misses=%d", shot, armed, misses)
			}
			// 下一轮让状态机看到同一张（settle 已结算完），把基线推上去
			f.Observe(coordless, at, 5*time.Second, true)
			continue
		}
		if step != FollowDisarm {
			t.Fatalf("third coordless step = %v", step)
		}
	}
	armed, _, note := f.Snapshot()
	if armed {
		t.Fatal("still armed after three coordless shots")
	}
	if note == "" || !strings.Contains(note, "没有坐标") {
		t.Fatalf("note = %q", note)
	}

	// 再手动截一张带坐标的 → 重新接管。
	manual := shotList(now.Add(10*time.Minute), true)
	if step := f.Observe(manual, now.Add(10*time.Minute), 5*time.Second, true); step != FollowIdle {
		t.Fatalf("rearm step = %v", step)
	}
	if armed, misses, _ := f.Snapshot(); !armed || misses != 0 {
		t.Fatalf("rearm armed=%v misses=%d", armed, misses)
	}
}

func TestFollowCountsMissingFileAsMiss(t *testing.T) {
	now := time.Now()
	var f FollowMachine
	f.Reset()
	f.Observe(shotList(now, true), now, 5*time.Second, true)
	if step := f.Observe(shotList(now, true), now.Add(6*time.Second), 5*time.Second, true); step != FollowPress {
		t.Fatalf("due step = %v", step)
	}
	// 按键没生效，也没写文件：等过 settle 窗口算一次失败，然后按间隔重试下一张。
	if step := f.Observe(shotList(now, true), now.Add(6*time.Second+followSettleWait+time.Second), 5*time.Second, true); step != FollowPress {
		t.Fatalf("retry step = %v", step)
	}
	if _, misses, _ := f.Snapshot(); misses != 1 {
		t.Fatalf("misses = %d", misses)
	}
}
