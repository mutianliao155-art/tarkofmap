package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func touchShot(t *testing.T, dir, name string, mod time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("chtimes %s: %v", name, err)
	}
	return path
}

func TestIsAutoShotWindow(t *testing.T) {
	dir := t.TempDir()
	old := exeFolder
	exeFolder = dir
	defer func() { exeFolder = old }()
	shotMarks.Lock()
	shotMarks.loaded = false
	shotMarks.times = nil
	shotMarks.lastSave = time.Time{}
	shotMarks.Unlock()

	now := time.Now()
	markAutoShot(now)

	cases := []struct {
		offset time.Duration
		want   bool
	}{
		{0, true},
		{2 * time.Second, true},
		{5 * time.Second, true},
		{6 * time.Second, false},
		{-2 * time.Second, false},
		{-31 * time.Second, false},
	}
	for _, c := range cases {
		if got := isAutoShot(now.Add(c.offset)); got != c.want {
			t.Errorf("isAutoShot(%+v) = %v, want %v", c.offset, got, c.want)
		}
	}
}

func TestRunShotCleanKeepsNewestAndSkipsManual(t *testing.T) {
	dir := t.TempDir()
	old := exeFolder
	exeFolder = dir
	defer func() { exeFolder = old }()
	shotMarks.Lock()
	shotMarks.loaded = false
	shotMarks.times = nil
	shotMarks.lastSave = time.Time{}
	shotMarks.Unlock()

	os.WriteFile(filepath.Join(dir, "shotclean.json"), []byte(`{"enabled":true,"keep":20}`), 0o644)

	base := time.Now().Add(-60 * time.Minute)
	for i := 0; i < 25; i++ {
		mod := base.Add(time.Duration(i) * time.Minute)
		touchShot(t, dir, "a"+itoa(i)+".png", mod)
		markAutoShot(mod.Add(-2 * time.Second)) // 按键在写盘前 2 秒
	}
	// 手动截图：没有对应的按键标记，必须留着。
	touchShot(t, dir, "m1.png", base.Add(-30*time.Minute))
	touchShot(t, dir, "m2.png", time.Now().Add(-2*time.Minute))

	deleted, _, err := runShotClean(dir, false)
	if err != nil {
		t.Fatalf("runShotClean: %v", err)
	}
	if deleted != 5 {
		t.Fatalf("deleted = %d, want 5", deleted)
	}
	for i := 0; i < 5; i++ {
		name := "a" + itoa(i) + ".png"
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s should be deleted", name)
		}
	}
	for i := 5; i < 25; i++ {
		name := "a" + itoa(i) + ".png"
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s should be kept: %v", name, err)
		}
	}
	for _, name := range []string{"m1.png", "m2.png"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("manual %s must be kept: %v", name, err)
		}
	}
}

func TestRunShotCleanDisabled(t *testing.T) {
	dir := t.TempDir()
	old := exeFolder
	exeFolder = dir
	defer func() { exeFolder = old }()
	shotMarks.Lock()
	shotMarks.loaded = false
	shotMarks.times = nil
	shotMarks.Unlock()
	os.WriteFile(filepath.Join(dir, "shotclean.json"), []byte(`{"enabled":false,"keep":20}`), 0o644)
	base := time.Now().Add(-40 * time.Minute)
	for i := 0; i < 22; i++ {
		mod := base.Add(time.Duration(i) * time.Minute)
		touchShot(t, dir, "f"+itoa(i)+".png", mod)
		markAutoShot(mod)
	}
	deleted, _, err := runShotClean(dir, false)
	if err != nil {
		t.Fatalf("runShotClean: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0 when disabled", deleted)
	}
	deleted, _, err = runShotClean(dir, true)
	if err != nil {
		t.Fatalf("force runShotClean: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("forced deleted = %d, want 2", deleted)
	}
}
