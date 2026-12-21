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
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// AssetInfo 是一组数据文件的「实际生效来源」记录（清单 23）。
//
// Source 只会是 disk / embed / empty；Reason 是回退或告警原因：
// "" / "missing" / "corrupt" / "stale" / "no_dir"。Version 取 JSON 顶层
// updated 或 version 字段，没有时回落 "unknown"。Checksum 与 SourceStamp 同格式
// （长度:sha256 前 16 字节），Size 是实际返回给调用方的字节数。
type AssetInfo struct {
	Name     string `json:"name"`
	Source   string `json:"source"`
	Reason   string `json:"reason"`
	Version  string `json:"version"`
	Checksum string `json:"checksum"`
	Size     int64  `json:"size"`
}

type assetMeta struct {
	dir  string
	info AssetInfo
}

var (
	assetWarnMu sync.RWMutex
	assetWarnFn func(string, ...any)
)

// SetWarnFunc 注入告警输出（main.go init 里接 fsutil.LogEvent）。
// 本包只依赖标准库，所以不能直接 import fsutil。
func SetWarnFunc(fn func(string, ...any)) {
	assetWarnMu.Lock()
	assetWarnFn = fn
	assetWarnMu.Unlock()
}

// coreAssetNames 是 /data-sources 与 /diagnose 巡检的「核心数据文件」清单。
// 顺序固定，方便报告与测试稳定对比。
var coreAssetNames = []string{
	"keys.json", "tasks.json",
	"doors.json", "loot.json", "caches.json", "dolls.json", "spawns.json", "switches.json",
	"transits.json", "weapons.json", "mapinfo.json", "items.json", "extracts.json",
	"task-guides.json", "quest-locale.json", "yx-markers.json", "yx-tree.json", "yx-tasks.json",
	"task-points.json", "task-fir.json", "task-unlock.json", "extract-switchneed.json",
}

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

	// meta 记录每个数据文件最近一次加载后的实际来源、版本与校验值（清单 23）。
	meta map[string]assetMeta
	// versions 按 SourceStamp 缓存「顶层 updated/version」解析结果，避免每拍都扫大 JSON。
	versions map[string]string
	// warned 是告警去重表（按 目录|文件名|原因）。
	warned map[string]bool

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
	return s.loadFile(dir, "keys.json", s.assetsFS, nil)
}

// LoadTasks 同样优先生效程序目录下的 tasks.json，方便补任务/改标注。
//
// dir == "" 的处置与 LoadKeys 一致：不拼相对路径、不隐式读工作目录。
func (s *Store) LoadTasks(dir string) []byte {
	return s.loadFile(dir, "tasks.json", s.assetsFS, nil)
}

// LoadLayerFile 读图层数据（钥匙门、资源点、散落物资）：磁盘优先、embed 兜底，
// 方便以后替换（见 AGENTS.md「别删根目录的磁盘 JSON」）。
//
// dir == "" 的处置与 LoadKeys 一致。
func (s *Store) LoadLayerFile(dir, name string) []byte {
	return s.loadFile(dir, name, s.layerFS, []byte("{}"))
}

// loadFile 是三个加载入口的共同实现：磁盘优先、embed 兜底，并在每次加载后
// 更新该文件的 AssetInfo 元数据（清单 23）。
func (s *Store) loadFile(dir, name string, embedFS fs.ReadFileFS, emptyFallback []byte) []byte {
	diskState := "no_dir"
	var diskData []byte
	var diskPath string
	if dir != "" {
		diskPath = filepath.Join(dir, name)
		if fi, err := os.Stat(diskPath); err != nil {
			if os.IsNotExist(err) {
				diskState = "missing"
			} else {
				diskState = "corrupt"
			}
		} else if fi.IsDir() {
			diskState = "corrupt"
		} else if data, ok := s.ReadCachedJSON(diskPath); ok {
			diskData = data
			diskState = "ok"
		} else {
			// 文件在磁盘上存在，但读不出来或不是合法 JSON：按损坏处理。
			diskState = "corrupt"
		}
	}

	embedData, embedErr := readFile(embedFS, name)
	embedOK := embedErr == nil
	embedVersion := ""
	if embedOK {
		embedVersion = s.versionOf(embedData)
	}

	if diskState == "ok" {
		diskVersion := s.versionOf(diskData)
		version := diskVersion
		if version == "" {
			version = embedVersion
		}
		if version == "" {
			version = "unknown"
		}
		info := AssetInfo{
			Name:     name,
			Source:   "disk",
			Reason:   "",
			Version:  version,
			Checksum: s.RawSourceStamp(diskData),
			Size:     int64(len(diskData)),
		}
		// 两边都有可比较的版本/日期，且磁盘版明显旧于内置版：仍然按既有的
		// 「磁盘优先」策略加载（不能悄悄改数据来源），但明确标注 stale 并告警。
		if diskVersion != "" && embedVersion != "" && versionOlder(diskVersion, embedVersion) {
			info.Reason = "stale"
			s.warnOnce(dir+"|"+name+"|stale",
				"数据来源：%s 磁盘文件版本 %s 旧于内置版本 %s（实际采用=disk 原因=stale 版本=%s 校验值=%s）",
				name, diskVersion, embedVersion, info.Version, info.Checksum)
		}
		s.setInfo(name, dir, info)
		return diskData
	}

	if embedOK {
		version := embedVersion
		if version == "" {
			version = "unknown"
		}
		info := AssetInfo{
			Name:     name,
			Source:   "embed",
			Reason:   diskState,
			Version:  version,
			Checksum: s.RawSourceStamp(embedData),
			Size:     int64(len(embedData)),
		}
		if diskState == "corrupt" {
			s.warnOnce(dir+"|"+name+"|corrupt",
				"数据来源：%s 磁盘文件 JSON 损坏，已回退内置数据（实际采用=embed 原因=corrupt 版本=%s 校验值=%s）",
				name, info.Version, info.Checksum)
		}
		s.setInfo(name, dir, info)
		return embedData
	}

	// 磁盘与内置都没有：LoadKeys/LoadTasks 回 nil，LoadLayerFile 回 "{}"（与旧语义一致）。
	reason := diskState
	if reason == "" || reason == "ok" {
		reason = "missing"
	}
	data := emptyFallback
	info := AssetInfo{
		Name:     name,
		Source:   "empty",
		Reason:   reason,
		Version:  "unknown",
		Checksum: s.RawSourceStamp(data),
		Size:     int64(len(data)),
	}
	if reason == "corrupt" {
		s.warnOnce(dir+"|"+name+"|corrupt",
			"数据来源：%s 磁盘文件 JSON 损坏且没有内置兜底（实际采用=empty 原因=corrupt 版本=unknown 校验值=%s）",
			name, info.Checksum)
	}
	s.setInfo(name, dir, info)
	return data
}

func (s *Store) setInfo(name, dir string, info AssetInfo) {
	s.mu.Lock()
	if s.meta == nil {
		s.meta = make(map[string]assetMeta)
	}
	s.meta[name] = assetMeta{dir: dir, info: info}
	s.mu.Unlock()
}

func (s *Store) warnOnce(key, format string, args ...any) {
	s.mu.Lock()
	if s.warned == nil {
		s.warned = make(map[string]bool)
	}
	if s.warned[key] {
		s.mu.Unlock()
		return
	}
	s.warned[key] = true
	s.mu.Unlock()
	assetWarnMu.RLock()
	fn := assetWarnFn
	assetWarnMu.RUnlock()
	if fn != nil {
		fn(format, args...)
	}
}

// versionOf 提取 JSON 顶层 updated / version 字段，并按 SourceStamp 缓存结果。
func (s *Store) versionOf(raw []byte) string {
	stamp := s.SourceStamp(raw)
	s.mu.RLock()
	if s.versions != nil {
		if v, ok := s.versions[stamp]; ok {
			s.mu.RUnlock()
			return v
		}
	}
	s.mu.RUnlock()
	v := extractVersion(raw)
	s.mu.Lock()
	if s.versions == nil {
		s.versions = make(map[string]string)
	}
	s.versions[stamp] = v
	s.mu.Unlock()
	return v
}

// extractVersion 从 JSON 顶层取 updated 或 version（updated 优先），取不到返回 ""。
func extractVersion(data []byte) string {
	if !json.Valid(data) {
		return ""
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return ""
	}
	for _, key := range []string{"updated", "version"} {
		raw, ok := top[key]
		if !ok {
			continue
		}
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if raw[0] == '"' {
			var v string
			if json.Unmarshal(raw, &v) == nil {
				if v = strings.TrimSpace(v); v != "" {
					return v
				}
			}
			continue
		}
		if raw[0] == '{' || raw[0] == '[' {
			continue
		}
		return string(raw)
	}
	return ""
}

// versionOlder 判断 disk 版本是否明显旧于 embed 版本。只在两者都可比较时返回 true：
// 先按日期/时间解析（updated 字段常见形态），再按数字段版本号比较，最后退化到字典序。
func versionOlder(disk, embed string) bool {
	d, e := strings.TrimSpace(disk), strings.TrimSpace(embed)
	if d == "" || e == "" {
		return false
	}
	if td, ok := parseVersionTime(d); ok {
		if te, ok2 := parseVersionTime(e); ok2 {
			return td.Before(te)
		}
	}
	if dn, ok := parseVersionParts(d); ok {
		if en, ok2 := parseVersionParts(e); ok2 {
			n := len(dn)
			if len(en) > n {
				n = len(en)
			}
			for i := 0; i < n; i++ {
				a, b := 0, 0
				if i < len(dn) {
					a = dn[i]
				}
				if i < len(en) {
					b = en[i]
				}
				if a != b {
					return a < b
				}
			}
			return false
		}
	}
	return d < e
}

func parseVersionTime(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02",
		"2006/01/02",
	} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func parseVersionParts(s string) ([]int, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if s == "" {
		return nil, false
	}
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '-' || r == '_' })
	if len(fields) == 0 {
		return nil, false
	}
	out := make([]int, 0, len(fields))
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// InspectAsset 刷新并返回某个数据文件当前实际采用的来源/版本/校验值。
// 只返回文件名与元数据，不带本机目录绝对路径。
func (s *Store) InspectAsset(dir, name string) AssetInfo {
	switch name {
	case "keys.json":
		_ = s.LoadKeys(dir)
	case "tasks.json":
		_ = s.LoadTasks(dir)
	default:
		_ = s.LoadLayerFile(dir, name)
	}
	s.mu.RLock()
	meta, ok := s.meta[name]
	s.mu.RUnlock()
	if ok && meta.dir == dir {
		return meta.info
	}
	return AssetInfo{Name: name, Source: "empty", Reason: "missing", Version: "unknown"}
}

// InspectCoreAssets 依次刷新并返回全部核心数据文件的 AssetInfo（/data-sources 与 /diagnose 用）。
func (s *Store) InspectCoreAssets(dir string) []AssetInfo {
	out := make([]AssetInfo, 0, len(coreAssetNames))
	for _, name := range coreAssetNames {
		out = append(out, s.InspectAsset(dir, name))
	}
	return out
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
