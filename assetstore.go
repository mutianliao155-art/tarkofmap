package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// assetstore.go —— 文件缓存与指纹的收口（目录模块化重构阶段 0）。
//
// 以前 fileCache 是 main.go 里的匿名包级结构体，main.go 的加载器、questlog.go 的
// sourceStamp、phone_opt_test.go 的断言三处跨文件直接摸字段。阶段 1～3 要把
// assets / quest / updater / phone 拆成 internal 包，先让它成为一个有名字、
// 有方法的类型：包外只经方法访问，拆包时才不会有循环依赖。
//
// 行为一字未改：缓存键仍是「路径 + 大小 + mtime」，指纹仍是「长度 + sha256 前 16 字节」，
// sourceStamp 仍靠「同起点、同长度」的底层数组复用缓存里的指纹。

// assetStoreEntry 是一份文件的缓存项。
type assetStoreEntry struct {
	data  []byte
	mtime time.Time
	size  int64
	// stamp 是这份字节的 sourceStamp，跟 data 一起缓存。
	//
	// 为什么放在这里：同一份 items.json 在一轮 /phone/board 里要过好几次指纹判重
	// （物品库、藏身处索引、任务需求索引各算一次），4.5 MB 的文件每次 SHA-256 都要几毫秒，
	// 手机面板 3 秒一刷就是持续的 CPU 白烧。指纹只跟字节内容有关，跟 (path, size, mtime)
	// 一一对应 —— 文件没变就是同一份字节，算一次就够了。文件真被重写了这里会整体换新
	// （新 data、stamp 重新算），所以不会把旧指纹套到新内容上。
	stamp string
}

// assetStore 是「磁盘 JSON 的字节缓存 + 指纹缓存」。
//
// 这几个 JSON 都是几百 KB 的大文件，页面每刷新一次都要重新读一遍：
// tasks.json 356KB、task-guides.json 883KB、loot.json 209KB……而且读完还要
// json.Valid 扫一遍全部字节。按「大小 + 修改时间」缓存住，文件被 update.go
// 重写了就自动重新读，改标注（手工编辑 tasks.json）同样能立刻生效。
type assetStore struct {
	mu      sync.RWMutex
	entries map[string]assetStoreEntry
}

func newAssetStore() *assetStore {
	return &assetStore{entries: make(map[string]assetStoreEntry)}
}

// defaultAssetStore 是包级默认实例：原有同名薄转发函数（readCachedJSON / sourceStamp /
// rawSourceStamp / loadKeys / loadTasks / loadLayerFile）都走它，未改动的调用方签名零破坏。
var defaultAssetStore = newAssetStore()

// readCachedJSON 读一个 JSON 文件并缓存；文件不存在或不是合法 JSON 时返回 ok=false。
func (s *assetStore) readCachedJSON(path string) ([]byte, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	s.mu.RLock()
	hit, ok := s.entries[path]
	s.mu.RUnlock()
	if ok && hit.size == fi.Size() && hit.mtime.Equal(fi.ModTime()) {
		return hit.data, true
	}
	data, err := os.ReadFile(path)
	if err != nil || !json.Valid(data) {
		return nil, false
	}
	s.mu.Lock()
	if s.entries == nil {
		s.entries = make(map[string]assetStoreEntry)
	}
	s.entries[path] = assetStoreEntry{data: data, mtime: fi.ModTime(), size: fi.Size(), stamp: s.rawSourceStamp(data)}
	s.mu.Unlock()
	return data, true
}

// cachedStamp 只读检查某份文件缓存里记下的指纹（排查与测试用；不读盘、不动字节）。
// 以前 phone_opt_test.go 直接摸 fileCache.entries[path].stamp，收口后走这个方法。
func (s *assetStore) cachedStamp(path string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ent, ok := s.entries[path]
	if !ok || ent.stamp == "" {
		return "", false
	}
	return ent.stamp, true
}

// loadKeys 优先用程序目录下的 keys.json，方便随时改；没有或格式不对就用内置的。
func (s *assetStore) loadKeys(dir string) []byte {
	if data, ok := s.readCachedJSON(filepath.Join(dir, "keys.json")); ok {
		return data
	}
	if data, err := assets.ReadFile("keys.json"); err == nil {
		return data
	}
	return nil
}

// loadTasks 同样优先生效程序目录下的 tasks.json，方便补任务/改标注。
func (s *assetStore) loadTasks(dir string) []byte {
	if data, ok := s.readCachedJSON(filepath.Join(dir, "tasks.json")); ok {
		return data
	}
	if data, err := assets.ReadFile("tasks.json"); err == nil {
		return data
	}
	return nil
}

// loadLayerFile 读图层数据（钥匙门、资源点、散落物资）：磁盘优先、embed 兜底，
// 方便以后替换（见 AGENTS.md「别删根目录的磁盘 JSON」）。
func (s *assetStore) loadLayerFile(dir, name string) []byte {
	if data, ok := s.readCachedJSON(filepath.Join(dir, name)); ok {
		return data
	}
	if data, err := layerAssets.ReadFile(name); err == nil {
		return data
	}
	return []byte("{}")
}

// sourceStamp 给一份字节算指纹：长度 + sha256 前 16 字节。1 MB 的 tasks.json 算一次约 1 毫秒，
// 解开成 map 要几十毫秒，所以按指纹判重是划算的。
//
// **指纹跟着文件缓存走**：readCachedJSON 读盘时把 stamp 一起存进 assetStoreEntry，
// 这里按「同一块底层数组」把它捞出来复用。原因是一轮 /phone/board 会对同一份 4.5 MB 的
// items.json 调好几次（loadPhoneItems / loadItemNeeds / loadTaskNeedIndex 各自判重），
// 每次重算 SHA-256 就是好几毫秒白烧，手机面板 3 秒一刷直接变成持续 CPU。
//
// 只认「同起点、同长度」的底层数组：缓存里的 data 一旦被替换就是新分配的字节，
// 旧指针不会原地改内容，所以不会把旧指纹套到新内容上。embed 兜底的数据不在缓存里，
// 照旧现算（它没有 (path, size, mtime) 可挂）。
func (s *assetStore) sourceStamp(raw []byte) string {
	if len(raw) == 0 {
		return s.rawSourceStamp(raw)
	}
	s.mu.RLock()
	for path, ent := range s.entries {
		if len(ent.data) != len(raw) || &ent.data[0] != &raw[0] {
			continue
		}
		if ent.stamp != "" {
			stamp := ent.stamp
			s.mu.RUnlock()
			return stamp
		}
		s.mu.RUnlock()
		stamp := s.rawSourceStamp(raw)
		s.mu.Lock()
		if cur, ok := s.entries[path]; ok && len(cur.data) == len(raw) && &cur.data[0] == &raw[0] {
			cur.stamp = stamp
			s.entries[path] = cur
		}
		s.mu.Unlock()
		return stamp
	}
	s.mu.RUnlock()
	return s.rawSourceStamp(raw)
}

// rawSourceStamp 是不走缓存的原始指纹计算（readCachedJSON 写缓存时也用它）。
func (s *assetStore) rawSourceStamp(raw []byte) string {
	sum := sha256.Sum256(raw)
	return strconv.Itoa(len(raw)) + ":" + hex.EncodeToString(sum[:16])
}

// ---------------------------------------------------------------------------
// 包级薄转发：签名与收口前完全一致，未改动的调用方零破坏。
// ---------------------------------------------------------------------------

func readCachedJSON(path string) ([]byte, bool) { return defaultAssetStore.readCachedJSON(path) }

func sourceStamp(raw []byte) string { return defaultAssetStore.sourceStamp(raw) }

func rawSourceStamp(raw []byte) string { return defaultAssetStore.rawSourceStamp(raw) }

func loadKeys(dir string) []byte { return defaultAssetStore.loadKeys(dir) }

func loadTasks(dir string) []byte { return defaultAssetStore.loadTasks(dir) }

func loadLayerFile(dir, name string) []byte { return defaultAssetStore.loadLayerFile(dir, name) }
