package fsutil

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestWriteFileAtomic 覆盖三种情况：新写、覆盖、失败后不留 .tmp。
func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.json")

	// 1) 目标不存在时也能写（rename 到不存在的名字是合法的）。
	if err := WriteFileAtomic(path, []byte(`{"a":1}`)); err != nil {
		t.Fatalf("新写失败：%v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读回失败：%v", err)
	}
	if string(got) != `{"a":1}` {
		t.Fatalf("内容不符：%q", got)
	}

	// 2) 覆盖：旧内容必须整份被顶掉，不能出现「旧的尾巴还在」。
	if err := WriteFileAtomic(path, []byte(`{"a":2}`)); err != nil {
		t.Fatalf("覆盖失败：%v", err)
	}
	got, _ = os.ReadFile(path)
	if string(got) != `{"a":2}` {
		t.Fatalf("覆盖后内容不符：%q（直接 WriteFile 只截断不清空，长度变短时会留尾巴）", got)
	}

	// 3) 成功路径不能留下临时文件（v1.2.87 起临时名是 path + ".tmp.<pid>.<seq>"，
	//    所以这里按前缀扫，而不是只看固定的 path+".tmp"）。
	if left := atomicTempLeftovers(t, path); len(left) > 0 {
		t.Fatalf("成功后不该留临时文件，实际 %v", left)
	}
}

// atomicTempLeftovers 列出目标文件旁边残留的临时文件。
func atomicTempLeftovers(t *testing.T, path string) []string {
	t.Helper()
	matches, err := filepath.Glob(path + ".tmp*")
	if err != nil {
		t.Fatalf("扫临时文件失败：%v", err)
	}
	return matches
}

// TestWriteFileAtomicTargetIsDir：写不进去的时候要清掉 .tmp 并返回错误。
//
// 用「目标是目录」制造稳定失败：os.Rename 把一个文件改名到一个**已存在的目录**上
// 在所有平台上都失败，不依赖权限模型（沙箱里 chmod 不一定生效）。
func TestWriteFileAtomicTargetIsDir(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "sub")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := WriteFileAtomic(target, []byte("x")); err == nil {
		t.Fatal("目标是目录时 rename 应该失败")
	}
	// 临时文件必须被清掉；留着它既占位置又会干扰下一次写盘。
	if left := atomicTempLeftovers(t, target); len(left) > 0 {
		t.Fatalf("失败后临时文件应该被删掉，实际 %v", left)
	}
	// 目录本身不能被破坏。
	if fi, err := os.Stat(target); err != nil || !fi.IsDir() {
		t.Fatalf("失败后目标目录应完好，实际 fi=%v err=%v", fi, err)
	}
}

// TestWriteFileAtomicSurvivesOldContent：核心契约 —— 写失败时旧文件必须完好。
//
// 这才是换原子写的目的：直接 os.WriteFile 会先截断，一旦中途失败，旧数据就没了。
//
// 制造失败的方式：把目标文件设成只读。Windows 上 os.Rename 走 MoveFileEx(REPLACE_EXISTING)，
// 覆盖只读文件会被拒（ERROR_ACCESS_DENIED），而临时文件本身照样写得进去 ——
// 正好落在「写成功、顶替失败」这条路径上。别的平台（rename 不关心目标属性）就跳过：
// 这条断言只对 Windows 有判别力，而本项目只有 Windows 目标。
func TestWriteFileAtomicSurvivesOldContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keep.json")
	want := `{"keep":"旧内容不能丢"}`
	if err := WriteFileAtomic(path, []byte(want)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

	if err := WriteFileAtomic(path, []byte(`{"new":1}`)); err == nil {
		t.Skip("当前平台允许覆盖只读文件，这条断言没有判别力（Windows 上会失败）")
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("写失败之后旧文件应该还在：%v", err)
	}
	if string(got) != want {
		t.Fatalf("写失败不该改动旧内容，实际 %q", got)
	}
	// 失败路径也不能把临时文件留在用户目录里。
	if left := atomicTempLeftovers(t, path); len(left) > 0 {
		t.Fatalf("失败后临时文件应该被清掉，实际 %v", left)
	}
}

// TestAtomicTempPathUnique 是 P0-3 的**确定性**判据：临时文件名必须每次都不同。
//
// 为什么单独钉这一条：并发那条测试（TestWriteFileAtomicConcurrent）是概率性的 ——
// 把临时名改回固定的 `.tmp` 之后它多半还是绿的（实测过：1 KB 内容全绿；256 KB 内容
// 也只是偶尔抓到），因为「A 的 rename 把 B 正在写的内容顶成正式文件」这个窗口只有
// 一两次系统调用那么宽。而这一条是纯函数断言：只要有人把名字写回固定值、
// 或者忘了带 pid / 序号，它立刻红。
func TestAtomicTempPathUnique(t *testing.T) {
	const path = `C:\data\tasks-selected.json`
	seen := make(map[string]bool, 1000)
	for i := 0; i < 1000; i++ {
		tmp := atomicTempPath(path)
		if !strings.HasPrefix(tmp, path+".tmp.") {
			t.Fatalf("临时文件名应以 %q 开头，实际 %q", path+".tmp.", tmp)
		}
		// pid 与序号都在名字里：跨进程 / 进程内都不会撞。
		if !strings.Contains(tmp, "."+strconv.Itoa(os.Getpid())+".") {
			t.Fatalf("临时文件名里没有 pid（跨进程会撞名）：%q", tmp)
		}
		if seen[tmp] {
			t.Fatalf("第 %d 次生成了重复的临时文件名：%q", i, tmp)
		}
		seen[tmp] = true
	}
}

// TestWriteFileAtomicConcurrent：多写者同时写同一个文件，读到的每一份都必须是完整、自洽的 JSON。
//
// 这是 P0-3 的**性质测试**：以前临时文件名固定成 `<path>.tmp`，两个写者会互相截断
// 对方正在写的那份，A 的 rename 把 B 写了一半的内容顶成正式文件 —— 结果是一份
// 「合法 JSON 但内容错」的文件，比半截 JSON 更难发现。
// 判据是内容自洽（pad 长度与内容必须只属于某一个写者），不是「JSON 能解析」：
// 拼接出来的文件往往是合法 JSON，只是内容对不上。
func TestWriteFileAtomicConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tasks-selected.json")

	const writers, rounds = 8, 12
	// 每条内容 256 KB 左右：大到一次 Write 会被系统拆成多段，才可能和别人的写交错。
	// 小内容（一两 KB）一次就写完了，固定临时名的老代码也能「碰巧」写出合法文件，
	// 这条测试就没有判别力了（实测过：用 1 KB 时把临时名改回固定 `.tmp` 仍然全绿）。
	padLen := 256 * 1024
	bodyFor := func(w, i int) []byte {
		pad := strings.Repeat(fmt.Sprintf("%d", w), padLen)
		return []byte(fmt.Sprintf(`{"writer":%d,"round":%d,"pad":%q}`, w, i, pad))
	}
	checkBody := func(raw []byte) error {
		var probe struct {
			Writer int    `json:"writer"`
			Round  int    `json:"round"`
			Pad    string `json:"pad"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			return fmt.Errorf("坏 JSON：%v", err)
		}
		if len(probe.Pad) != padLen {
			return fmt.Errorf("pad 长度 %d ≠ %d（内容被截断/拼接）", len(probe.Pad), padLen)
		}
		want := fmt.Sprintf("%d", probe.Writer)
		if strings.Trim(probe.Pad, want) != "" {
			return fmt.Errorf("pad 里混进了别的写者的内容（writer=%d）", probe.Writer)
		}
		return nil
	}

	// 先写一份「正式格式」的初值：读者可能在任何一次写入之前就读到它。
	if err := WriteFileAtomic(path, bodyFor(0, 0)); err != nil {
		t.Fatal(err)
	}

	var (
		writersWG sync.WaitGroup
		readerWG  sync.WaitGroup
		mu        sync.Mutex
		firstErr  error
		stop      = make(chan struct{})
	)
	record := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
	}

	// 读者：任何一刻读到的都必须是完整、合法、内容自洽的 JSON。
	//
	// 读失败要允许瞬时错误：Windows 上 rename 顶替目标的那一瞬间，目标会被短暂独占，
	// os.ReadFile 会报 sharing violation。那是「这一拍没读到」，不是「文件坏了」——
	// 真实代码（loadTaskState）也是这么处理的：读不到就当默认值，下一拍再读。
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		transient := 0
		for {
			select {
			case <-stop:
				return
			default:
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				transient++
				if transient > 200 {
					record(fmt.Errorf("连续 %d 次读不到（不是瞬时占用）：%w", transient, err))
					return
				}
				time.Sleep(time.Millisecond)
				continue
			}
			transient = 0
			if err := checkBody(raw); err != nil {
				record(err)
				return
			}
			time.Sleep(time.Millisecond) // 别把 CPU 和文件句柄全占满
		}
	}()

	for w := 0; w < writers; w++ {
		writersWG.Add(1)
		go func(w int) {
			defer writersWG.Done()
			for i := 0; i < rounds; i++ {
				body := bodyFor(w, i)
				// 读者一直在开这个文件，Windows 上 Go 的 open 不带 FILE_SHARE_DELETE，
				// rename 顶替目标时会被拒（ACCESS_DENIED）。WriteFileAtomic 自己已经重试
				// 3×20ms，这里再给几轮重试：本测试要断言的是「内容不会坏」，
				// 不是「在持续读压下每次 rename 都能一次成功」（后者是 Windows 的物理限制，
				// 真实代码遇到它只记一条日志，下一拍再写）。
				var err error
				for attempt := 0; attempt < 10; attempt++ {
					if err = WriteFileAtomic(path, body); err == nil {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				if err != nil {
					record(fmt.Errorf("第 %d 个写者第 %d 轮写失败：%w", w, i, err))
					return
				}
			}
		}(w)
	}

	writersWG.Wait()
	close(stop)
	readerWG.Wait()
	mu.Lock()
	err := firstErr
	mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	// 收尾：文件必须是最后某个写者写进去的完整内容。
	raw, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if err := checkBody(raw); err != nil {
		t.Fatalf("最终文件不完整：%v", err)
	}
	if left := atomicTempLeftovers(t, path); len(left) > 0 {
		t.Fatalf("并发写完不该留下临时文件，实际 %v", left)
	}
}
