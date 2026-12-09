package main

// questGenCheck 的登录记录缓存（P1-A2）：它每 3 秒被 /quest-events 轮询踩一次，
// 以前每次都 os.ReadFile 最近两个会话目录的 output 日志（实测常驻 6.7 MB/s 读盘）。
// 这里钉三件事：① 指纹没变就不读盘；② 文件变了必须重读；③ > 2 MB 的日志走流式路径时
// 结果要和「整份一次读」完全一致（头部探针不能吃掉尾部那次换档登录）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testProfileA = "670f22650dc91bbd690e2b0a"
	testProfileB = "670f22650dc91bbd690e2b0b"
)

// profileLoginLine 造一行真实格式的「选档」日志（1.0.4.6 起的格式，见 profileLoginRe）。
func profileLoginLine(at, profile string) string {
	return at + ".363|1.3.5.1.48982|Info|output|application|PrepareSelectedProfileLocally ProfileId:" +
		profile + " AccountId:7492594\n"
}

func resetProfileLoginCacheForTest(t *testing.T) {
	t.Helper()
	profileLoginCache.Lock()
	profileLoginCache.stamp, profileLoginCache.at, profileLoginCache.samples = "", time.Time{}, nil
	profileLoginCache.Unlock()
}

// writeLoginLog 造一个会话目录 + 一份 output 日志，返回日志路径。
func writeLoginLog(t *testing.T, root, body string) string {
	t.Helper()
	session := filepath.Join(root, "log_2026.12.02_23-00-00_1.3.5.1.48982")
	if err := os.MkdirAll(session, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(session, "2026.12.02_23-00-00_1.3.5.1.48982 output_000.log")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScanProfileLoginsCachedHitsAndInvalidates(t *testing.T) {
	root := t.TempDir()
	path := writeLoginLog(t, root, profileLoginLine("2026-12-02 23:00:01", testProfileA))
	resetProfileLoginCacheForTest(t)

	files := questLogFilesLimit(root, questStartupDirs)
	if len(files) != 1 {
		t.Fatalf("应只看到 1 份日志，拿到 %v", files)
	}

	base := profileLoginFileReads.Load()
	first := scanProfileLoginsCached(files)
	if len(first) != 1 || first[0].Profile != testProfileA {
		t.Fatalf("第一次读到的登录记录不对：%+v", first)
	}
	if reads := profileLoginFileReads.Load() - base; reads != 1 {
		t.Fatalf("第一次应该真读 1 份日志，实际 %d", reads)
	}

	// 指纹没变（路径 + 大小 + mtime）→ 直接复用，不再碰磁盘。
	second := scanProfileLoginsCached(files)
	if len(second) != 1 || second[0].Profile != testProfileA {
		t.Fatalf("缓存命中后结果不对：%+v", second)
	}
	if reads := profileLoginFileReads.Load() - base; reads != 1 {
		t.Fatalf("缓存命中后又读了盘（累计 %d 次）", reads)
	}

	// 同一个文件追加了一行「换档」→ 大小变了，必须重读并拿到新档案。
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(profileLoginLine("2026-12-03 09:00:00", testProfileB)); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	third := scanProfileLoginsCached(files)
	if len(third) != 2 {
		t.Fatalf("文件变了之后应读到 2 条登录记录，拿到 %d: %+v", len(third), third)
	}
	if third[1].Profile != testProfileB || third[1].At != "2026-12-03 09:00:00" {
		t.Fatalf("最新一次登录没读出来：%+v", third)
	}
	if reads := profileLoginFileReads.Load() - base; reads != 2 {
		t.Fatalf("文件变了应该再读 1 次（累计 2 次），实际 %d", reads)
	}
}

// 指纹没变但时间窗过了：兜底重读一次（防「改了又改回去」这种指纹相同的极端情况）。
func TestScanProfileLoginsCacheTTLExpiry(t *testing.T) {
	root := t.TempDir()
	writeLoginLog(t, root, profileLoginLine("2026-12-02 23:00:01", testProfileA))
	resetProfileLoginCacheForTest(t)
	files := questLogFilesLimit(root, questStartupDirs)

	oldTTL := profileLoginCacheTTL
	profileLoginCacheTTL = 10 * time.Millisecond
	t.Cleanup(func() { profileLoginCacheTTL = oldTTL })

	base := profileLoginFileReads.Load()
	scanProfileLoginsCached(files)
	time.Sleep(40 * time.Millisecond)
	scanProfileLoginsCached(files)
	if reads := profileLoginFileReads.Load() - base; reads != 2 {
		t.Fatalf("时间窗过期后应该重读一次（累计 2 次），实际 %d", reads)
	}
}

// > 2 MB 的日志走「头部 512KB 探针 + 行式流扫」：结果必须和整份读完全一致，
// 尤其不能只认头部那次登录而漏掉尾部的换档记录。
func TestScanProfileLoginsLargeFileMatchesFullRead(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString(profileLoginLine("2026-12-01 10:00:00", testProfileA))
	filler := "2026-12-01 10:00:01.000|1.3.5.1.48982|Info|output|application|FrameTicks:160000 frameRate:60\n"
	b.WriteString(strings.Repeat(filler, 25000))
	b.WriteString(profileLoginLine("2026-12-04 20:00:00", testProfileB))

	path := filepath.Join(dir, "2026.12.01_10-00-00_1.3.5.1.48982 output_000.log")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() <= profileLoginFullReadMax {
		t.Fatalf("样本只有 %d 字节，没超过大文件阈值 %d", info.Size(), profileLoginFullReadMax)
	}

	full := profileLoginsInText(b.String())
	got := scanProfileLogins([]string{path})
	if len(got) != len(full) || len(got) != 2 {
		t.Fatalf("流式读到 %d 条 / 整份读 %d 条（期望 2 条）: %+v", len(got), len(full), got)
	}
	for i := range full {
		if got[i].At != full[i].At || got[i].Profile != full[i].Profile {
			t.Fatalf("第 %d 条不一致：流式 %+v / 整份 %+v", i, got[i], full[i])
		}
	}
	if got[len(got)-1].Profile != testProfileB {
		t.Fatalf("尾部的换档登录被漏掉了：%+v", got)
	}
}
