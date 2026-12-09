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
