package assets

// store.go —— 磁盘 JSON 的字节缓存与指纹（目录模块化重构阶段 1，L0 基础设施）。
//
// 以前这份逻辑在根目录 assetstore.go 的 assetStore 里，只能被 package main 用；
// 阶段 2 要拆 internal/catalog 与 internal/mapstate，它们都要「磁盘优先 + embed 兜底 +
// 按指纹判重」，所以先把它抬成只依赖标准库的子包。
//
// 行为一字未改：缓存键仍是「路径 + 大小 + mtime」，指纹仍是「长度 + sha256 前 16 字节」，
// SourceStamp 仍靠「同起点、同长度」的底层数组复用缓存里的指纹。
//
// 依赖分层铁律：本包只许 import Go 标准库。两份 fs 由宿主注入（根包的 assets / layerAssets 是
// embed.FS，测试里可以是 fstest.MapFS），所以这里一个项目内包都不能出现。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Entry 是一份文件的缓存项。
type Entry struct {
	data  []byte
	mtime time.Time
	size  int64
	// stamp 是这份字节的 SourceStamp，跟 data 一起缓存。
	//
	// 为什么放在这里：同一份 items.json 在一轮 /phone/board 里要过好几次指纹判重
	// （物品库、藏身处索引、任务需求索引各算一次），4.5 MB 的文件每次 SHA-256 都要几毫秒，
	// 手机面板 3 秒一刷就是持续的 CPU 白烧。指纹只跟字节内容有关，跟 (path, size, mtime)
	// 一一对应 —— 文件没变就是同一份字节，算一次就够了。文件真被重写了这里会整体换新
	// （新 data、stamp 重新算），所以不会把旧指纹套到新内容上。
	stamp string
}

// Store 是「磁盘 JSON 的字节缓存 + 指纹缓存」。
//
// 这几个 JSON 都是几百 KB 的大文件，页面每刷新一次都要重新读一遍：
// tasks.json 356KB、task-guides.json 883KB、loot.json 209KB……而且读完还要
// json.Valid 扫一遍全部字节。按「大小 + 修改时间」缓存住，文件被 update 流程
// 重写了就自动重新读，改标注（手工编辑 tasks.json）同样能立刻生效。
type Store struct {
	mu      sync.RWMutex
	entries map[string]Entry

	// assetsFS 是「随二进制一起嵌进来」的那份数据（keys.json / tasks.json），
	// layerFS 是图层数据（doors.json / loot.json / items.json …）。
	// 两者分开注入是因为根包本来就是两份 embed.FS，合并会改变兜底取到哪一份。
	assetsFS fs.ReadFileFS
	layerFS  fs.ReadFileFS
}

// NewStore 建一个缓存实例。两份 fs 都可以是 nil（测试里只验其中一条兜底时），
// 为 nil 的一侧直接当作「没有内置数据」，不会 panic。
func NewStore(assetsFS, layerFS fs.ReadFileFS) *Store {
	return &Store{
		entries:  make(map[string]Entry),
		assetsFS: assetsFS,
		layerFS:  layerFS,
	}
}

// ReadCachedJSON 读一个 JSON 文件并缓存；文件不存在或不是合法 JSON 时返回 ok=false。
func (s *Store) ReadCachedJSON(path string) ([]byte, bool) {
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
		s.entries = make(map[string]Entry)
	}
	s.entries[path] = Entry{data: data, mtime: fi.ModTime(), size: fi.Size(), stamp: s.RawSourceStamp(data)}
	s.mu.Unlock()
	return data, true
}

// CachedStamp 只读检查某份文件缓存里记下的指纹（排查与测试用；不读盘、不动字节）。
func (s *Store) CachedStamp(path string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ent, ok := s.entries[path]
	if !ok || ent.stamp == "" {
		return "", false
	}
	return ent.stamp, true
}

// LoadKeys 优先用程序目录下的 keys.json，方便随时改；没有或格式不对就用内置的。
//
// dir == "" 时**跳过磁盘那一路**：filepath.Join("", "keys.json") 得到的是相对路径
// "keys.json"，会悄悄读到进程的工作目录 —— 那是「谁在哪启动程序就决定用哪份数据」，
// 比读不到更糟。空目录只表示「没有覆盖层」，直接用内置数据。
func (s *Store) LoadKeys(dir string) []byte {
	if dir != "" {
		if data, ok := s.ReadCachedJSON(filepath.Join(dir, "keys.json")); ok {
			return data
		}
	}
	if data, err := readFile(s.assetsFS, "keys.json"); err == nil {
		return data
	}
	return nil
}

// LoadTasks 同样优先生效程序目录下的 tasks.json，方便补任务/改标注。
//
// dir == "" 的处置与 LoadKeys 一致：不拼相对路径、不隐式读工作目录。
func (s *Store) LoadTasks(dir string) []byte {
	if dir != "" {
		if data, ok := s.ReadCachedJSON(filepath.Join(dir, "tasks.json")); ok {
			return data
		}
	}
	if data, err := readFile(s.assetsFS, "tasks.json"); err == nil {
		return data
	}
	return nil
}

// LoadLayerFile 读图层数据（钥匙门、资源点、散落物资）：磁盘优先、embed 兜底，
// 方便以后替换（见 AGENTS.md「别删根目录的磁盘 JSON」）。
//
// dir == "" 的处置与 LoadKeys 一致。
func (s *Store) LoadLayerFile(dir, name string) []byte {
	if dir != "" {
		if data, ok := s.ReadCachedJSON(filepath.Join(dir, name)); ok {
			return data
		}
	}
	if data, err := readFile(s.layerFS, name); err == nil {
		return data
	}
	return []byte("{}")
}

// readFile 是 fs.ReadFileFS 的 nil 安全包装：注入方没给这份 fs 时按「读不到」处理。
func readFile(fsys fs.ReadFileFS, name string) ([]byte, error) {
	if fsys == nil {
		return nil, fs.ErrNotExist
	}
	return fsys.ReadFile(name)
}

// SourceStamp 给一份字节算指纹：长度 + sha256 前 16 字节。1 MB 的 tasks.json 算一次约 1 毫秒，
// 解开成 map 要几十毫秒，所以按指纹判重是划算的。
//
// **指纹跟着文件缓存走**：ReadCachedJSON 读盘时把 stamp 一起存进 Entry，
// 这里按「同一块底层数组」把它捞出来复用。原因是一轮 /phone/board 会对同一份 4.5 MB 的
// items.json 调好几次（loadPhoneItems / loadItemNeeds / loadTaskNeedIndex 各自判重），
// 每次重算 SHA-256 就是好几毫秒白烧，手机面板 3 秒一刷直接变成持续 CPU。
//
// 只认「同起点、同长度」的底层数组：缓存里的 data 一旦被替换就是新分配的字节，
// 旧指针不会原地改内容，所以不会把旧指纹套到新内容上。embed 兜底的数据不在缓存里，
// 照旧现算（它没有 (path, size, mtime) 可挂）。
func (s *Store) SourceStamp(raw []byte) string {
	if len(raw) == 0 {
		return s.RawSourceStamp(raw)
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
		stamp := s.RawSourceStamp(raw)
		s.mu.Lock()
		if cur, ok := s.entries[path]; ok && len(cur.data) == len(raw) && &cur.data[0] == &raw[0] {
			cur.stamp = stamp
			s.entries[path] = cur
		}
		s.mu.Unlock()
		return stamp
	}
	s.mu.RUnlock()
	return s.RawSourceStamp(raw)
}

// RawSourceStamp 是不走缓存的原始指纹计算（ReadCachedJSON 写缓存时也用它）。
func (s *Store) RawSourceStamp(raw []byte) string {
	return RawSourceStamp(raw)
}

// RawSourceStamp 是包级版本：不需要 Store 也能算「长度 + sha256 前 16 字节」。
// 语义与 (*Store).RawSourceStamp 完全一致，后者的存在只为调用点读起来顺。
func RawSourceStamp(raw []byte) string {
	sum := sha256.Sum256(raw)
	return strconv.Itoa(len(raw)) + ":" + hex.EncodeToString(sum[:16])
}
