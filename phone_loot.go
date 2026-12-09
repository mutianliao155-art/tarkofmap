package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// 已拿清单（phone-loot.json）：手机和电脑共用一份，换局清空
// ---------------------------------------------------------------------------

type phoneLootSaved struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Count int    `json:"count,omitempty"`
	At    int64  `json:"at,omitempty"`
	// Text 存下当时认出来的那行 OCR 原文。已拿清单要跨设备、跨重启，
	// 不存下来的话回到「拿到」页就只剩结果，认错了没法回看是读歪还是匹配歪。
	Text string `json:"text,omitempty"`
}

type phoneLootFile struct {
	Raid     string              `json:"raid"`
	Items    []phoneLootSaved    `json:"items"`
	Packed   map[string][]string `json:"packed"` // 任务 id → 已经带上的东西（名字）
	Baseline bool                `json:"baseline"`
	At       int64               `json:"at"`
}

var phoneLootStore struct {
	sync.Mutex
	loaded bool
	data   phoneLootFile
}

func phoneLootPath() string {
	return filepath.Join(exeFolder, "phone-loot.json")
}

func clonePacked(in map[string][]string) map[string][]string {
	out := map[string][]string{}
	for k, v := range in {
		out[k] = append([]string{}, v...)
	}
	return out
}

// clonePhoneLoot 深拷贝一份清单：Items 切片和 Packed 里的每个子切片都要另开一份。
//
// 为什么必须拷贝：清单是「内存缓存 + 磁盘文件」双份，而 Items 是切片。
// 以前热路径只拷了 Packed，Items 直接共享底层数组，于是 A 请求 append 出来的元素
// 会出现在 B 请求拿到的列表里、A 的 del 会改掉 B 正在序列化的数据 ——
// 表现是「删掉的东西又回来了」「同一件东西出现两次」这种没法复现的错乱。
func clonePhoneLoot(in phoneLootFile) phoneLootFile {
	out := in
	out.Items = append([]phoneLootSaved{}, in.Items...)
	out.Packed = clonePacked(in.Packed)
	if out.Packed == nil {
		out.Packed = map[string][]string{}
	}
	return out
}

func loadPhoneLoot() phoneLootFile {
	phoneLootStore.Lock()
	defer phoneLootStore.Unlock()
	return loadPhoneLootLocked()
}

// loadPhoneLootLocked 是 loadPhoneLoot 的无锁版本，只能给已经持锁的调用方用
// （updatePhoneLoot 在锁里既要读又要写，再调带锁的那份就是自己等自己）。
func loadPhoneLootLocked() phoneLootFile {
	if phoneLootStore.loaded {
		return clonePhoneLoot(phoneLootStore.data)
	}
	var data phoneLootFile
	if raw, err := os.ReadFile(phoneLootPath()); err == nil && json.Valid(raw) {
		if json.Unmarshal(raw, &data) == nil {
			// 读到坏文件就当空的重来，别让手机端整块白屏
		}
	}
	if data.Packed == nil {
		data.Packed = map[string][]string{}
	}
	data.Items = append([]phoneLootSaved{}, data.Items...)
	phoneLootStore.loaded = true
	phoneLootStore.data = clonePhoneLoot(data)
	return clonePhoneLoot(data)
}

func savePhoneLoot(data phoneLootFile) error {
	phoneLootStore.Lock()
	defer phoneLootStore.Unlock()
	return savePhoneLootLocked(data)
}

// savePhoneLootLocked 是 savePhoneLoot 的无锁版本（同上，只能给已持锁的调用方用）。
//
// 写盘走 writeFileAtomic：以前是手写 `phone-loot.json.tmp` + os.Rename，固定临时名
// 让「抓一张」和手机上的 +1 / 删除 互相截断对方的内容（见 atomicfile.go 的说明）。
func savePhoneLootLocked(data phoneLootFile) error {
	if data.Packed == nil {
		data.Packed = map[string][]string{}
	}
	if data.Items == nil {
		data.Items = []phoneLootSaved{}
	}
	data.At = time.Now().Unix()
	// 缓存里存一份深拷贝：调用方手里那份还会被继续改（比如 handler 直接把 data 编成响应），
	// 共享底层数组就等于把缓存也改了。
	phoneLootStore.data = clonePhoneLoot(data)
	phoneLootStore.loaded = true
	out, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return writeFileAtomic(phoneLootPath(), out)
}

// updatePhoneLoot 是改已拿清单的唯一入口：持同一把 phoneLootMu 完成
// load → fn(&data) → 写盘 → 更新内存缓存。
//
// 以前每个写点各写一遍「load → 改 → savePhoneLoot」，两个请求交错时后写的那个
// 用自己那份旧快照把前一个的结果整份盖掉（手机连点 +1、同时桌面「抓一张」就会丢条目）。
// fn 里不要再调 loadPhoneLoot / savePhoneLoot / updatePhoneLoot（会死锁）；
// 要报「参数不对」就返回 phoneLootBadRequest，handler 会翻成 400。
func updatePhoneLoot(fn func(*phoneLootFile) error) (phoneLootFile, error) {
	phoneLootStore.Lock()
	defer phoneLootStore.Unlock()
	data := loadPhoneLootLocked()
	if err := fn(&data); err != nil {
		return data, err
	}
	if err := savePhoneLootLocked(data); err != nil {
		return data, err
	}
	return loadPhoneLootLocked(), nil
}

// phoneLootBadRequest 是「这次请求本身不合法」的标记（缺 name / 未知 action）。
// handler 靠它区分 400 和 500：参数错不该报成「保存失败」。
type phoneLootBadRequest string

func (e phoneLootBadRequest) Error() string { return string(e) }

// ensurePhoneRaid 换局就清空已拿清单：同一局的识别结果才是「刚拿到的」。
func ensurePhoneRaid(raidID string) phoneLootFile {
	data := loadPhoneLoot()
	if raidID == "" || data.Raid == raidID {
		return data
	}
	// 换局清空也走 updatePhoneLoot：两次 load 之间可能已经有人换过局/记过账，
	// 在锁里再确认一次，别把别人刚记下的东西清掉。
	updated, err := updatePhoneLoot(func(f *phoneLootFile) error {
		if f.Raid == raidID {
			return nil // 别人已经换过局了，这次什么都不用做
		}
		logEvent("phone: 换局 %q → %q，清空已拿清单（旧 %d 条）", f.Raid, raidID, len(f.Items))
		f.Raid = raidID
		f.Items = []phoneLootSaved{}
		f.Packed = map[string][]string{}
		f.Baseline = false
		return nil
	})
	if err != nil {
		logEvent("phone: 换局清空已拿清单写盘失败: %v", err)
		return data
	}
	return updated
}
