package mapstate

// 手动选图 / 选层 / 当前局 这三组状态原本是根目录 main.go 里的匿名全局变量：
//
//	var lastMap struct{ sync.RWMutex; ID, Raid string; loaded bool }
//	var mapChoice struct{ sync.RWMutex; ID, Raid string }
//	var floorChoice struct{ sync.RWMutex; Map, Raid, Image string }
//	var activeState struct{ sync.RWMutex; Map, Raid string }
//
// 它们被 /position、/manual-map、/manual-floor、手机面板同时读写，全部靠调用方
// 自己拿锁 —— 谁忘了加锁也不会报错，只会静默读到半截。收口成 Manager 之后，
// 所有访问点都走方法，锁在内部。
//
// 没有匿名全局状态之后还有一个好处：测试可以造一个干净实例，不用再「先存旧值、
// defer 还原」。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"tarkovmap/internal/fsutil"
)

// Manager 封装上面 4 组状态：最近一局（落盘）、手动选图、手动选层、当前识别到的局。
type Manager struct {
	// lastMap 是「上一局识别到的地图」：还没进战局时先把那张图铺上，进局自动切换。
	lastMu     sync.Mutex
	lastID     string
	lastRaid   string
	lastLoaded bool

	// mapChoice 是桌面端手动选的图，只对选它时那一局有效（换局自动交还日志识别）。
	mapMu   sync.RWMutex
	mapID   string
	mapRaid string

	// floorChoice 是手动切的楼层，按「地图」记忆：换图才交还给按高度/样本判断。
	floorMu    sync.RWMutex
	floorMap   string
	floorRaid  string
	floorImage string

	// active 只记录最近一次识别到的图和局，供切换楼层时绑定。
	activeMu   sync.RWMutex
	activeMap  string
	activeRaid string

	appDirMu sync.RWMutex
	appDir   func() string

	// floorStab 是楼层切换防抖状态（清单 07）：跨 mapID / raidID 自动清空，
	// 手动锁层不经过它（ResolveManualFloor 永远最后覆盖）。
	floorStab floorStabState
}

// DefaultManager 是包级默认实例：根目录所有旧调用点都转发到它。
var DefaultManager = &Manager{}

// SetAppDirProvider 是 DefaultManager.SetAppDirProvider 的包级快捷方式，
// 让根目录 init() 里那句「交出 exeFolder」读起来就是一步动作。
func SetAppDirProvider(fn func() string) {
	DefaultManager.SetAppDirProvider(fn)
}

// SetAppDirProvider 注入「程序所在目录」的取法。根目录传 exeFolder，
// last-map.json 就落在 exe 同级目录（与其它运行态 JSON 一致）。
func (m *Manager) SetAppDirProvider(fn func() string) {
	m.appDirMu.Lock()
	m.appDir = fn
	m.appDirMu.Unlock()
}

func (m *Manager) appDirValue() string {
	m.appDirMu.RLock()
	fn := m.appDir
	m.appDirMu.RUnlock()
	if fn == nil {
		return ""
	}
	return fn()
}

// LastMapPath 是 last-map.json 的位置：程序目录优先，没拿到 exe 目录时落到当前目录。
func (m *Manager) LastMapPath() string {
	if dir := m.appDirValue(); dir != "" {
		return filepath.Join(dir, "last-map.json")
	}
	return "last-map.json"
}

// RememberedMap 读上一局的图与 RaidId，首次调用时从磁盘懒加载一次。
func (m *Manager) RememberedMap() (string, string) {
	m.lastMu.Lock()
	defer m.lastMu.Unlock()
	if !m.lastLoaded {
		m.lastLoaded = true
		if data, err := os.ReadFile(m.LastMapPath()); err == nil {
			var stored struct{ ID, Raid string }
			if json.Unmarshal(data, &stored) == nil {
				m.lastID, m.lastRaid = stored.ID, stored.Raid
			}
		}
	}
	return m.lastID, m.lastRaid
}

// RememberMap 记下这一局的图并原子落盘。id 为空时什么都不做（别把旧记录冲掉）。
func (m *Manager) RememberMap(id, raid string) {
	if id == "" {
		return
	}
	m.lastMu.Lock()
	m.lastID, m.lastRaid = id, raid
	m.lastMu.Unlock()
	if data, err := json.Marshal(struct{ ID, Raid string }{id, raid}); err == nil {
		// 原子写：每进一局都要重写一次，被杀进程时留半截 JSON 会让
		// RememberedMap 静默退回"没有上一局"，用户看到的是开局前不铺图。
		_ = fsutil.WriteFileAtomic(m.LastMapPath(), data)
	}
}

// ResetRememberedMap 清掉内存里的上一局记录（测试与「换日志目录」时用），
// 下一次 RememberedMap 会重新从磁盘读。
func (m *Manager) ResetRememberedMap() {
	m.lastMu.Lock()
	m.lastID, m.lastRaid, m.lastLoaded = "", "", false
	m.lastMu.Unlock()
}

// SetManualMap 记下桌面端手动选的图；空 id 表示「交还给日志识别」。
func (m *Manager) SetManualMap(id string) {
	m.mapMu.Lock()
	m.mapID, m.mapRaid = id, ""
	m.mapMu.Unlock()
}

// ManualMapState 读当前手动选图状态（测试与「保存/还原」用）。
func (m *Manager) ManualMapState() (string, string) {
	m.mapMu.RLock()
	defer m.mapMu.RUnlock()
	return m.mapID, m.mapRaid
}

// RestoreManualMap 原样写回手动选图状态，不重置 RaidId。
func (m *Manager) RestoreManualMap(id, raid string) {
	m.mapMu.Lock()
	m.mapID, m.mapRaid = id, raid
	m.mapMu.Unlock()
}

// PickedMap 读「手动选的图」，并顺手维护「只对选时那一局有效」的规则：
// 一旦日志识别出的是另一局（RaidId 变了），手动选择自动交还给日志。
//
// 这段逻辑原来只长在 /position 里，手机面板要用就得再抄一份 —— 抄出来的第二份
// 一定会和第一份分叉（这个仓库已经踩过好几次：地名摆位、居中公式）。所以收口到这里。
func (m *Manager) PickedMap(activeRaid string) string {
	m.mapMu.Lock()
	defer m.mapMu.Unlock()
	manual := m.mapID
	if manual == "" {
		return ""
	}
	if m.mapRaid == "" && activeRaid != "" {
		m.mapRaid = activeRaid
	}
	if m.mapRaid != "" && activeRaid != "" && m.mapRaid != activeRaid {
		m.mapID, m.mapRaid, manual = "", "", ""
	}
	return manual
}

// SetManualFloor 记下手动切的楼层（image 为空表示「自动」）。
func (m *Manager) SetManualFloor(mapID, raidID, image string) {
	m.floorMu.Lock()
	m.floorMap, m.floorRaid, m.floorImage = mapID, raidID, image
	m.floorMu.Unlock()
}

// ClearManualFloor 清掉手动楼层，回到自动判层。
func (m *Manager) ClearManualFloor() {
	m.SetManualFloor("", "", "")
}

// ManualFloorState 读手动楼层的完整三元组（测试里保存/还原用）。
func (m *Manager) ManualFloorState() (mapID, raidID, image string) {
	m.floorMu.RLock()
	defer m.floorMu.RUnlock()
	return m.floorMap, m.floorRaid, m.floorImage
}

// ResolveManualFloor 给出「当前该用哪一层」，并维护「按地图记忆」的规则：
// 换到别的图就整个作废，同一张图才沿用玩家选的那层。
//
// 不跟着 RaidId 走 —— 日志里的 RaidId 偶尔会抖动，跟着它会让选择无故丢失。
func (m *Manager) ResolveManualFloor(activeMapID string) string {
	m.floorMu.Lock()
	defer m.floorMu.Unlock()
	if m.floorMap != "" && m.floorMap != activeMapID {
		m.floorMap, m.floorRaid, m.floorImage = "", "", ""
		return ""
	}
	if m.floorImage != "" && m.floorMap == activeMapID {
		return m.floorImage
	}
	return ""
}

// SetActive 记下最近一次识别到的图和局。
func (m *Manager) SetActive(mapID, raidID string) {
	m.activeMu.Lock()
	m.activeMap, m.activeRaid = mapID, raidID
	m.activeMu.Unlock()
}

// Active 读最近一次识别到的图和局。
func (m *Manager) Active() (string, string) {
	m.activeMu.RLock()
	defer m.activeMu.RUnlock()
	return m.activeMap, m.activeRaid
}
