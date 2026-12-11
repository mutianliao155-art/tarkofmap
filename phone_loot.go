package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

// phoneLootPathIn 返回某一份清单的路径：folder 为空就是当前程序目录（exeFolder）那一份，
// 也就是 loadPhoneLoot / savePhoneLoot 读写的同一份。
func phoneLootPathIn(folder string) string {
	if folder == "" {
		return phoneLootPath()
	}
	return filepath.Join(folder, "phone-loot.json")
}

// samePhoneLootPath 判断两个路径是不是同一份清单。
// Windows 路径大小写不敏感，所以先 abs + clean 再 EqualFold，别直接比字符串
// （exeFolder 可能带不同的卷前缀或大小写）。
func samePhoneLootPath(a, b string) bool {
	if a == b {
		return true
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return strings.EqualFold(filepath.Clean(absA), filepath.Clean(absB))
}

// normalizePhoneLoot 补齐 Items / Packed，并把 Items 另开一份。
// 空清单必须是空切片而不是 nil —— nil 切片编成 JSON 是 null，手机端拿到 null 会当成
// 「没有这个字段」，和空数组不是一回事。
func normalizePhoneLoot(data phoneLootFile) phoneLootFile {
	data.Items = append([]phoneLootSaved{}, data.Items...)
	if data.Packed == nil {
		data.Packed = map[string][]string{}
	}
	return data
}

// loadPhoneLootLocked 是 loadPhoneLoot 的无锁版本，只能给已经持锁的调用方用
// （updatePhoneLoot 在锁里既要读又要写，再调带锁的那份就是自己等自己）。
func loadPhoneLootLocked() phoneLootFile {
	return loadPhoneLootAtLocked(phoneLootPath(), true)
}

// loadPhoneLootAtLocked 按路径读清单，调用方必须已持 phoneLootStore 锁。
//
// cached 只对「程序目录那一份」为 true：phoneLootStore 里只有一个缓存槽，
// 拿它去存别的目录（updatePhoneLootForRaid 的 folder 参数）就是跨目录串账。
func loadPhoneLootAtLocked(path string, cached bool) phoneLootFile {
	if cached && phoneLootStore.loaded {
		return clonePhoneLoot(phoneLootStore.data)
	}
	data := readPhoneLootFile(path)
	if cached {
		phoneLootStore.loaded = true
		phoneLootStore.data = clonePhoneLoot(data)
	}
	return data
}

// readPhoneLootFile 直接读盘：文件存在但读不懂时先隔离备份，再按空清单继续。
//
// 以前是 `if raw, err := os.ReadFile(...); err == nil && json.Valid(raw)` —— 后半句不成立
// 就什么都不做，data 停在零值，下一次写盘（换局清空、手机 +1）就把那份半截 JSON 直接
// 覆盖掉：上一局拿到的记录永久没了，app.log 里一个字都没有。
func readPhoneLootFile(path string) phoneLootFile {
	empty := func() phoneLootFile {
		return phoneLootFile{Items: []phoneLootSaved{}, Packed: map[string][]string{}}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		// 文件不存在 = 第一次跑，正常。别的错误（被占用 / 没权限）也按空清单继续，
		// 但要说一声，否则「清单怎么老是空的」只能靠猜。读不动不隔离：
		// 文件本身可能是好的，只是这一次没读到。
		if !os.IsNotExist(err) {
			logEvent("phone: 已拿清单读不出来（%s），本次按空清单继续: %v", filepath.Base(path), err)
		}
		return empty()
	}
	var data phoneLootFile
	if !json.Valid(raw) {
		quarantinePhoneLoot(path, len(raw), "JSON 语法错误")
		return empty()
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		quarantinePhoneLoot(path, len(raw), "字段结构不对")
		return empty()
	}
	return normalizePhoneLoot(data)
}

// quarantinePhoneLoot 把读不动的清单改名成 `<名字>.corrupt-<unix 时间戳>` 隔离。
//
// 三条约定：
//  1. 只改名，不复制、不删除、也不在备份上再写：用户那一局的记录可能只在这里面，
//     留着还能手工救回来；
//  2. 备份名已经被占（同一秒内连判两次损坏）就加 -2 / -3，**绝不顶掉上一份备份**；
//  3. 日志只写「哪个文件、多少字节、为什么坏」，不写内容：清单是玩家拿到了什么，
//     没必要进 app.log，而坏文件可能是任何东西，原样打进去只会污染日志。
//
// 返回备份路径。改名失败（被占用 / HIPS 拒写）时返回空串并记日志 —— 那种情况下
// 下一次写盘仍会覆盖原文件，但 app.log 里至少留下了「这里坏过」的线索，不是静默吞掉。
func quarantinePhoneLoot(path string, size int, reason string) string {
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	backup := ""
	for i := 1; i <= 100; i++ {
		cand := path + ".corrupt-" + stamp
		if i > 1 {
			cand += "-" + strconv.Itoa(i)
		}
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			backup = cand
			break
		}
	}
	if backup == "" {
		logEvent("phone: 已拿清单损坏（%s，%d 字节），备份名都被占了，原文件先留着",
			reason, size)
		return ""
	}
	if err := os.Rename(path, backup); err != nil {
		logEvent("phone: 已拿清单损坏（%s，%d 字节），隔离备份失败，原文件先留着: %v",
			reason, size, err)
		return ""
	}
	logEvent("phone: 已拿清单损坏（%s，%d 字节），已隔离为 %s，按空清单继续",
		reason, size, filepath.Base(backup))
	return backup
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
	return savePhoneLootAtLocked(phoneLootPath(), true, data)
}

// savePhoneLootAtLocked 先写盘、**写成功了才**更新内存缓存。
//
// 顺序以前是反的（先 phoneLootStore.data = clone… 再 writeFileAtomic），代价很实在：
// 写盘失败（磁盘满、被杀软 / 索引服务占着、HIPS 拒写）时函数返回 err，可内存里已经是新值，
// 之后每次 loadPhoneLoot 都命中缓存、把这份根本没落盘的清单当成真的 —— 用户看到「加上了」，
// 重启后全部消失；更糟的是中途任何一次写盘成功，都会把这份幻影数据顶成正式文件。
//
// cached=false 用于 folder 指向别处的清单：那种路径没有缓存槽，只能读写盘本身。
func savePhoneLootAtLocked(path string, cached bool, data phoneLootFile) error {
	data = normalizePhoneLoot(data)
	data.At = time.Now().Unix()
	// 缩进写：这份文件是「这一局拿到了什么」的唯一凭据，出问题时用户会直接把内容发过来，
	// 单行几百 KB 的 JSON 在聊天窗口里没法看。条目上限 400 条，体积可以接受。
	out, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	// 顺序不能反：写盘失败时内存缓存必须保持旧值，否则「加上了」只是幻觉。
	if err := writeFileAtomic(path, out); err != nil {
		return err
	}
	if cached {
		phoneLootStore.data = clonePhoneLoot(data)
		phoneLootStore.loaded = true
	}
	return nil
}

// updatePhoneLoot 是改已拿清单的唯一入口：持同一把 phoneLootMu 完成
// load → fn(&data) → 写盘 → 更新内存缓存。
//
// 以前每个写点各写一遍「load → 改 → savePhoneLoot」，两个请求交错时后写的那个
// 用自己那份旧快照把前一个的结果整份盖掉（手机连点 +1、同时桌面「抓一张」就会丢条目）。
// fn 里不要再调 loadPhoneLoot / savePhoneLoot / updatePhoneLoot（会死锁）；
// 要报「参数不对」就返回 phoneLootBadRequest，handler 会翻成 400。
func updatePhoneLoot(fn func(*phoneLootFile) error) (phoneLootFile, error) {
	path := phoneLootPath()
	phoneLootStore.Lock()
	defer phoneLootStore.Unlock()
	data := loadPhoneLootAtLocked(path, true)
	if err := fn(&data); err != nil {
		return data, err
	}
	if err := savePhoneLootAtLocked(path, true, data); err != nil {
		return data, err
	}
	return loadPhoneLootAtLocked(path, true), nil
}

// phoneLootTarget 把 folder 参数翻成「要读写的路径 + 能不能走内存缓存」。
//
// phoneLootStore 只有一个缓存槽，装的就是当前程序目录那一份清单；folder 为空、
// 或者显式传进来的目录正好是同一份文件（调用方常把 exeFolder 传进来）时才算 cached。
// 别的目录只能读写盘本身 —— 拿同一个槽去存两份目录就是跨目录串账。
func phoneLootTarget(folder string) (string, bool) {
	path := phoneLootPathIn(folder)
	return path, samePhoneLootPath(path, phoneLootPath())
}

// updatePhoneLootForRaid 是跨局事务入口：加载 → 换局就重置 → 执行 fn → 原子写盘并更新缓存，
// 全部在**同一次** phoneLootStore 锁里完成。
//
// 这里**不许**再调 ensurePhoneRaid / updatePhoneLoot：那两个会重新拿同一把锁，
// 一个变成自我递归到栈溢出，一个是自己等自己（sync.Mutex 不可重入）。
//
// 为什么必须有它：抓图识别原本是「先 ensurePhoneRaid(raidID)、再 updatePhoneLoot(记条目)」
// 两步、两次持锁，中间插进另一个请求就串账 ——
//   - 别人刚按新局记下的条目，被这次换局的清空一起抹掉；
//   - 或上一局的条目落进新局的清单，手机「拿到」页把旧东西报成本局新增。
// 清空与写入放进同一个锁之后，外部只可能看到「旧局 + 旧条目」或「新局 + 新条目」两个一致快照。
//
// folder 为空 = 程序目录那一份（有内存缓存）；给了目录就读写那个目录下的 phone-loot.json，
// 并且不碰全局缓存（缓存只有一个槽，串过去就是跨目录串账）。
// fn 里不要再调 loadPhoneLoot / savePhoneLoot / updatePhoneLoot / updatePhoneLootForRaid（会死锁）。
func updatePhoneLootForRaid(folder, raidID string, fn func(*phoneLootFile)) (phoneLootFile, error) {
	path, cached := phoneLootTarget(folder)
	phoneLootStore.Lock()
	defer phoneLootStore.Unlock()
	data := loadPhoneLootAtLocked(path, cached)
	// 换局判断放在锁里：两次 load 之间可能已经有人换过局 / 记过账，
	// 在锁里再确认一次 —— raid 已经等于 raidID 时不会重置，也就不会清掉别人刚记下的东西。
	if raidID != "" && data.Raid != raidID {
		logEvent("phone: 换局 %q -> %q，清空已拿清单（%s）", data.Raid, raidID, filepath.Base(path))
		data = phoneLootFile{Raid: raidID, Packed: map[string][]string{}}
	}
	if fn != nil {
		fn(&data)
	}
	if err := savePhoneLootAtLocked(path, cached, data); err != nil {
		return data, err
	}
	return clonePhoneLoot(data), nil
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
	// 换局清空也走 updatePhoneLootForRaid：两次 load 之间可能已经有人换过局 / 记过账，
	// 在锁里再确认一次 —— raid 已经等于 raidID 时它不会重置，也就不会清掉别人刚记下的东西。
	updated, err := updatePhoneLootForRaid("", raidID, nil)
	if err != nil {
		logEvent("phone: 换局清空已拿清单写盘失败: %v", err)
		return data
	}
	return updated
}
