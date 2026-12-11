package main

// 已拿清单（phone-loot.json）的两条回归（P0-6）：
//  1. loadPhoneLoot 热路径必须返回与内存缓存**互相隔离**的深拷贝 ——
//     以前只拷了 Packed，Items 共享底层数组，A 请求的 append / del 会改到 B 正在用的数据；
//  2. 全部写动作走 updatePhoneLoot（同一把锁里 load → 改 → 写盘），并发 add / del 不丢也不串。
//
// 测试全部在 t.TempDir() 里跑，exeFolder 指到临时目录 —— 绝不碰用户根目录的真实
// phone-loot.json（项目红线）。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// withPhoneLootDir 把 exeFolder 指到临时目录，并清掉清单的内存缓存（包级状态）。
func withPhoneLootDir(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	old := exeFolder
	exeFolder = dir
	resetPhoneLootStore()
	t.Cleanup(func() {
		exeFolder = old
		resetPhoneLootStore()
	})
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, "phone-loot.json"), []byte(body), 0o644); err != nil {
			t.Fatalf("写测试清单失败：%v", err)
		}
	}
	return dir
}

func resetPhoneLootStore() {
	phoneLootStore.Lock()
	phoneLootStore.loaded = false
	phoneLootStore.data = phoneLootFile{}
	phoneLootStore.Unlock()
}

// 热路径（缓存命中）以前直接 `data := phoneLootStore.data`，Items 是同一个底层数组：
// 调用方 append / 改元素会污染缓存，下一个请求读到的是被别人改过的数据。
func TestLoadPhoneLootHotPathIsolated(t *testing.T) {
	withPhoneLootDir(t, `{"raid":"raid-1","items":[{"id":"i1","name":"绳索","count":2}],`+
		`"packed":{"t1":["绳索","绷带"]},"baseline":true,"at":1}`)

	cold := loadPhoneLoot()
	if len(cold.Items) != 1 || cold.Items[0].Name != "绳索" {
		t.Fatalf("冷读没读到清单：%+v", cold.Items)
	}
	// 改动第一次读到的副本：改元素 + 改 Packed 里的子切片 + append。
	cold.Items[0].Name = "被改坏了"
	cold.Packed["t1"][0] = "被改坏了"
	cold.Items = append(cold.Items, phoneLootSaved{ID: "i2", Name: "多出来的"})

	hot := loadPhoneLoot() // 这一份来自内存缓存（热路径）
	if len(hot.Items) != 1 {
		t.Fatalf("热路径把调用方的 append 带进了缓存：%+v", hot.Items)
	}
	if hot.Items[0].Name != "绳索" {
		t.Fatalf("热路径返回的切片和缓存共享底层数组（元素被改）：%+v", hot.Items)
	}
	if got := hot.Packed["t1"][0]; got != "绳索" {
		t.Fatalf("Packed 子切片没隔离：%q", got)
	}

	// 反向也要隔离：改热路径这一份，不能影响下一次读。
	hot.Items[0].Count = 999
	again := loadPhoneLoot()
	if again.Items[0].Count != 2 {
		t.Fatalf("改热路径的副本污染了缓存：%+v", again.Items)
	}
}

// 并发 add / del：每次都在锁里读最新状态再改，一条都不能丢、不能重复。
func TestUpdatePhoneLootConcurrentAddDel(t *testing.T) {
	dir := withPhoneLootDir(t, "")
	if _, err := updatePhoneLoot(func(f *phoneLootFile) error {
		f.Raid = "raid-1"
		f.Baseline = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	const writers, perWriter = 6, 24
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				name := fmt.Sprintf("物品-%d-%d", w, i)
				if _, err := updatePhoneLoot(func(f *phoneLootFile) error {
					f.Items = append(f.Items, phoneLootSaved{ID: "same-id", Name: name, Count: 1})
					return nil
				}); err != nil {
					errs <- fmt.Errorf("第 %d 个写者第 %d 轮加：%w", w, i, err)
					return
				}
				// 一半立刻删掉：删除也必须只删自己那条。
				if i%2 == 0 {
					if _, err := updatePhoneLoot(func(f *phoneLootFile) error {
						out := f.Items[:0]
						for _, it := range f.Items {
							if it.Name != name {
								out = append(out, it)
							}
						}
						f.Items = out
						return nil
					}); err != nil {
						errs <- fmt.Errorf("第 %d 个写者第 %d 轮删：%w", w, i, err)
						return
					}
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// 每个写者留下 i%2==1 的 12 条（i = 1,3,…,23）。
	want := writers * (perWriter / 2)
	final := loadPhoneLoot()
	if len(final.Items) != want {
		t.Fatalf("并发增删后条数不对：想要 %d 条，实际 %d 条", want, len(final.Items))
	}
	seen := map[string]int{}
	for _, it := range final.Items {
		seen[it.Name]++
	}
	for name, n := range seen {
		if n != 1 {
			t.Fatalf("%q 出现了 %d 次（重复记账）", name, n)
		}
	}

	// 磁盘上那份必须和内存一致，而且是合法 JSON（写盘走 writeFileAtomic）。
	raw, err := os.ReadFile(filepath.Join(dir, "phone-loot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored phoneLootFile
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("清单文件不是合法 JSON：%v，内容 %q", err, raw)
	}
	if len(stored.Items) != want {
		t.Fatalf("文件里只落了 %d 条，内存里 %d 条", len(stored.Items), want)
	}
	if stored.Raid != "raid-1" || !stored.Baseline {
		t.Fatalf("raid/baseline 被写坏了：%+v", stored)
	}
	// 固定名 .tmp 早就该没有了。
	if _, err := os.Stat(filepath.Join(dir, "phone-loot.json.tmp")); !os.IsNotExist(err) {
		t.Fatalf("不该再写固定名 phone-loot.json.tmp，实际 err=%v", err)
	}
}

// updatePhoneLoot 里报「参数不对」要让 handler 能翻成 400，而不是 500「保存失败」。
func TestUpdatePhoneLootBadRequest(t *testing.T) {
	withPhoneLootDir(t, "")
	_, err := updatePhoneLoot(func(f *phoneLootFile) error {
		return phoneLootBadRequest("缺少 name")
	})
	if err == nil {
		t.Fatal("应该返回错误")
	}
	var bad phoneLootBadRequest
	if !errors.As(err, &bad) {
		t.Fatalf("错误类型不对：%T %v", err, err)
	}
	if string(bad) != "缺少 name" {
		t.Fatalf("提示文案丢了：%q", string(bad))
	}
}

// 写盘失败时内存缓存必须保持旧值。以前 savePhoneLootLocked 先把新值塞进
// phoneLootStore.data、再 writeFileAtomic，落盘一失败（磁盘满 / 被杀软占着 / HIPS 拒写）
// 内存里就留着一份没落盘的幻影数据：界面上「加上了」，重启后全没；更糟的是中途任何
// 一次写盘成功都会把这份幻影顶成正式文件。
func TestSavePhoneLootWriteFailureKeepsCache(t *testing.T) {
	dir := withPhoneLootDir(t, `{"raid":"raid-1","items":[{"id":"i1","name":"绳索","count":2}],`+
		`"packed":{"t1":["绳索"]},"baseline":true,"at":1}`)

	before := loadPhoneLoot() // 冷读一次，把缓存建起来
	if len(before.Items) != 1 || before.Items[0].Name != "绳索" {
		t.Fatalf("冷读没读到清单：%+v", before.Items)
	}

	// 让后面的每一次写盘都失败：把清单所在目录整个删掉，writeFileAtomic 写临时文件时
	// 父目录不存在，必然报错。比改权限 / 设只读稳 —— Windows 上只读标志对 os.Rename 不生效。
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("删测试目录失败：%v", err)
	}

	_, err := updatePhoneLoot(func(f *phoneLootFile) error {
		f.Items = append(f.Items, phoneLootSaved{ID: "i2", Name: "绷带", Count: 1})
		f.Baseline = true
		return nil
	})
	if err == nil {
		t.Fatal("目录都没了，写盘居然成功了？")
	}

	after := loadPhoneLoot()
	if len(after.Items) != 1 || after.Items[0].Name != "绳索" || after.Items[0].Count != 2 {
		t.Fatalf("写盘失败后内存缓存被污染了：%+v", after.Items)
	}
	if after.Raid != "raid-1" {
		t.Fatalf("写盘失败后 Raid 被改了：%q", after.Raid)
	}
	if got := after.Packed["t1"]; len(got) != 1 || got[0] != "绳索" {
		t.Fatalf("写盘失败后 Packed 被改了：%+v", after.Packed)
	}
	if !after.Baseline {
		t.Fatal("写盘失败后 Baseline 被改了")
	}
}

// 损坏的 phone-loot.json 必须改名隔离成 .corrupt-*，不许静默覆盖。
// 覆盖掉的可能是用户这一局拿到的全部记录，而且旧代码连一行日志都不留。
func TestLoadPhoneLootCorruptQuarantined(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"半截 JSON", `{"raid":"raid-1","items":[{"id":"i1",`, "语法"},
		{"字段类型不对", `{"raid":123,"items":[]}`, "结构"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := withPhoneLootDir(t, c.body)

			data := loadPhoneLoot()
			if len(data.Items) != 0 || data.Raid != "" {
				t.Fatalf("损坏文件应该按空清单继续，实际 %+v", data)
			}
			if data.Packed == nil {
				t.Fatal("空清单的 Packed 不能是 nil（编成 JSON 会变 null）")
			}

			// 备份：恰好一份，内容必须和原文件逐字节一致（改名，不是截断/重写）。
			backups, err := filepath.Glob(filepath.Join(dir, "phone-loot.json.corrupt-*"))
			if err != nil {
				t.Fatalf("扫备份失败：%v", err)
			}
			if len(backups) != 1 {
				t.Fatalf("应该隔离出恰好 1 份备份，实际 %d 份：%v", len(backups), backups)
			}
			got, err := os.ReadFile(backups[0])
			if err != nil {
				t.Fatalf("备份读不出来：%v", err)
			}
			if string(got) != c.body {
				t.Fatalf("备份内容不是原文件：想要 %q，实际 %q", c.body, got)
			}

			// 原路径此时不该还在（改名而不是复制）：之后写盘会新建一份干净的。
			if _, err := os.Stat(filepath.Join(dir, "phone-loot.json")); !os.IsNotExist(err) {
				t.Fatalf("损坏文件应该已经被改名移走，实际 err=%v", err)
			}

			// 真正写一次清单：新文件必须合法，备份必须还在、内容一字节不改。
			updated, err := updatePhoneLoot(func(f *phoneLootFile) error {
				f.Raid = "raid-2"
				f.Items = append(f.Items, phoneLootSaved{ID: "n1", Name: "新的一局"})
				return nil
			})
			if err != nil {
				t.Fatalf("隔离后写新清单失败：%v", err)
			}
			if updated.Raid != "raid-2" || len(updated.Items) != 1 {
				t.Fatalf("隔离后新清单不对：%+v", updated)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "phone-loot.json"))
			if err != nil {
				t.Fatalf("新清单没落盘：%v", err)
			}
			var stored phoneLootFile
			if err := json.Unmarshal(raw, &stored); err != nil {
				t.Fatalf("新清单不是合法 JSON：%v，内容 %q", err, raw)
			}
			if stored.Raid != "raid-2" || len(stored.Items) != 1 {
				t.Fatalf("新清单内容不对：%+v", stored)
			}

			again, err := filepath.Glob(filepath.Join(dir, "phone-loot.json.corrupt-*"))
			if err != nil {
				t.Fatalf("再扫备份失败：%v", err)
			}
			if len(again) != 1 || again[0] != backups[0] {
				t.Fatalf("写新清单时把备份顶掉了：%v", again)
			}
			keep, err := os.ReadFile(backups[0])
			if err != nil || string(keep) != c.body {
				t.Fatalf("备份内容被改了：%v / %q", err, keep)
			}
		})
	}
}

// 跨局事务：换局清空 + fn 写入必须在同一把锁里完成，否则并发两局的识别结果会串账。
//
// 判别力：下面两个写者分别代表 A 局、B 局同时在抓图。旧实现是
// 「ensurePhoneRaid(raidID) 持一次锁 → updatePhoneLoot(fn) 再持一次锁」，两次之间插进
// 另一个局的请求，就会出现「Raid 已经是 B 局、Items 里还躺着 A 局的条目」——
// 读者那条「条目名必须带当前 Raid 前缀」的断言直接抓到。单锁事务只可能给出一致快照。
func TestUpdatePhoneLootForRaidAtomic(t *testing.T) {
	dir := withPhoneLootDir(t, "")

	// 先摆一局旧数据：3 条条目 + packed + 基线。
	if _, err := updatePhoneLoot(func(f *phoneLootFile) error {
		f.Raid = "raid-old"
		f.Baseline = true
		f.Packed = map[string][]string{"t1": {"旧局带上的"}}
		for i := 1; i <= 3; i++ {
			f.Items = append(f.Items, phoneLootSaved{
				ID: "old", Name: fmt.Sprintf("raid-raid-old-old%d", i), Count: 1,
			})
		}
		return nil
	}); err != nil {
		t.Fatalf("预置旧局清单失败：%v", err)
	}

	// 换局那一刻，fn 里看到的状态必须已经是「清干净的新局」。
	seenClean := false
	got, err := updatePhoneLootForRaid(dir, "raid-new", func(f *phoneLootFile) {
		seenClean = true
		if f.Raid != "raid-new" {
			t.Errorf("fn 里 Raid 还是 %q，换局没生效", f.Raid)
		}
		if len(f.Items) != 0 {
			t.Errorf("换局后 Items 没清空：%+v", f.Items)
		}
		if len(f.Packed) != 0 {
			t.Errorf("换局后 Packed 没清空：%+v", f.Packed)
		}
		if f.Baseline {
			t.Error("换局后 Baseline 没重置")
		}
		f.Items = append(f.Items, phoneLootSaved{ID: "n1", Name: "raid-raid-new-new1", Count: 1})
	})
	if err != nil {
		t.Fatalf("换局事务失败：%v", err)
	}
	if !seenClean {
		t.Fatal("fn 没被调用")
	}
	if got.Raid != "raid-new" || len(got.Items) != 1 {
		t.Fatalf("换局后应该只有 1 条新局条目，实际 %+v", got)
	}

	// 同一局再进一次：不许清空，条目累加。
	got, err = updatePhoneLootForRaid(dir, "raid-new", func(f *phoneLootFile) {
		if len(f.Items) != 1 {
			t.Errorf("同局不该清空，实际 %d 条：%+v", len(f.Items), f.Items)
		}
		f.Items = append(f.Items, phoneLootSaved{ID: "n2", Name: "raid-raid-new-new2", Count: 1})
	})
	if err != nil {
		t.Fatalf("同局事务失败：%v", err)
	}
	if len(got.Items) != 2 {
		t.Fatalf("同局追加后应该 2 条，实际 %d 条", len(got.Items))
	}

	// 事务返回之前写盘就已经成功了：磁盘那份必须和内存一致（Baseline 是 false）。
	raw, err := os.ReadFile(filepath.Join(dir, "phone-loot.json"))
	if err != nil {
		t.Fatalf("事务报成功却没落盘：%v", err)
	}
	var stored phoneLootFile
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("清单文件不是合法 JSON：%v，内容 %q", err, raw)
	}
	if stored.Raid != "raid-new" || len(stored.Items) != 2 || stored.Baseline {
		t.Fatalf("落盘的清单不对：%+v", stored)
	}

	// 并发版：两局同时抓图，读者全程检查「条目名和 Raid 必须同属一局」。
	stop := make(chan struct{})
	badCh := make(chan string, 1)
	var reader sync.WaitGroup
	reader.Add(1)
	go func() {
		defer reader.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			snap := loadPhoneLoot()
			want := "raid-" + snap.Raid + "-"
			for _, it := range snap.Items {
				if !strings.HasPrefix(it.Name, want) {
					select {
					case badCh <- fmt.Sprintf("串账：Raid=%q 的清单里混进了 %q", snap.Raid, it.Name):
					default:
					}
					return
				}
			}
			runtime.Gosched()
		}
	}()

	const rounds = 20
	var writers sync.WaitGroup
	errCh := make(chan error, 2)
	for _, raid := range []string{"raid-a", "raid-b"} {
		writers.Add(1)
		go func(raid string) {
			defer writers.Done()
			for i := 0; i < rounds; i++ {
				if _, err := updatePhoneLootForRaid(dir, raid, func(f *phoneLootFile) {
					f.Items = append(f.Items, phoneLootSaved{ID: "c", Name: "raid-" + raid + "-新"})
				}); err != nil {
					errCh <- fmt.Errorf("%s 第 %d 轮：%w", raid, i, err)
					return
				}
			}
		}(raid)
	}
	writers.Wait()
	close(stop)
	reader.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发写失败：%v", err)
	}
	select {
	case msg := <-badCh:
		t.Fatal(msg)
	default:
	}

	// 收尾也必须一致：Raid 与 Items 同属一局，且不是空的。
	final := loadPhoneLoot()
	if final.Raid != "raid-a" && final.Raid != "raid-b" {
		t.Fatalf("并发结束后 Raid 不对：%q", final.Raid)
	}
	if len(final.Items) == 0 {
		t.Fatalf("并发结束后清单不该是空的：%+v", final)
	}
	want := "raid-" + final.Raid + "-"
	for _, it := range final.Items {
		if !strings.HasPrefix(it.Name, want) {
			t.Fatalf("收尾串账：Raid=%q 里混进了 %q", final.Raid, it.Name)
		}
	}
}
