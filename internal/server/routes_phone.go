package server

// routes_phone.go —— 手机「行动面板」的接口与页面（T12 从根目录迁入本包）。
//
// 页面走 /phone/（带斜杠）：这样页面里所有 fetch 都能写成相对路径 board / snap / find，
// 桌面端是 /phone/board，手机端是 /<token>/phone/board，同一份 HTML 两边都能用。
// 别忘了 /phone/ 是子树匹配，具体接口要各自注册，Go 1.22 的 mux 会优先挑更长的模式。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/phone"
	"tarkovmap/internal/quest"
)

// phoneBoardCache 是「一屏数据」的小 LRU（最多 4 个 key）。
//
// 手机每 3 秒轮询一次 /phone/board，而一屏要解析 tasks/items/guides 三份大 JSON，
// 不缓存会让单核一直烧着。DetectRaid 本来也是每 3 秒扫一次新日志，这个间隔对得上。
//
// 为什么要多槽：默认模式（不带 map）和指定 map 的请求会交替打进来，单槽时它们互相冲刷 ——
// 每切一次就整份重建，缓存命中率接近 0。4 个槽足够放下默认模式 + 用户当天查的几张图，
// 又不会让内存无限长。
//
// 缓存项直接存**预序列化好的 body 和 ETag**：命中时只 w.Write(body)（304 时连 body 都不写），
// 不再每次 json.NewEncoder(w).Encode(data) 把整屏 JSON 重编一遍。
type phoneBoardCacheEntry struct {
	key  string
	at   time.Time
	body []byte
	etag string
}

// phoneBoardCacheMaxKeys 是 LRU 的槽数（默认 key 是空串，所以 4 个槽 = 默认模式 + 3 张图）。
const phoneBoardCacheMaxKeys = 4

var phoneBoardCache struct {
	sync.Mutex
	entries []phoneBoardCacheEntry // 最近用过的在前，末尾是最久未用的
}

// phoneBoardCacheTTL 是缓存有效期。抽成常量是为了测试能改小，生产仍是 3 秒。
var phoneBoardCacheTTL = 3 * time.Second

// InvalidatePhoneBoardCache 立刻作废全部缓存。
//
// 为什么要它：3 秒缓存本身只挡「同一屏连点刷新」，但**状态一变就必须立刻看到**。
// 交了任务、勾了已带上、抓了一张图之后，如果还要等最多 3 秒才反映，用户会以为没生效
// 再点一次 —— 那才是真正的「点了没反应」。所以凡是改动任务状态或战利品清单的地方，
// 写完立刻清空（多槽时不能只清一个 key：不知道调用方之前命中的是哪张图）。
func InvalidatePhoneBoardCache() {
	phoneBoardCache.Lock()
	phoneBoardCache.entries = nil
	phoneBoardCache.Unlock()
}

// invalidatePhoneBoardCache 是包内短名（路由里的调用点保持迁移前的写法）。
func invalidatePhoneBoardCache() { InvalidatePhoneBoardCache() }

// init 把 phone 域的两个缓存失效挂到包级钩子上。
//
// 为什么放 init 而不是 main()：单测不经过 main()，直接调领域函数、直接打 Handler
// （/manual-map、/tasks-selected…）也要完整触发失效。
// 注册一次、多方受益：状态变更（任务进度/藏身处等级/手动选图/战利品）走 RegisterStateMutatedHook，
// /update-data 收尾走 RegisterDataUpdatedHook。
func init() {
	RegisterStateMutatedHook(invalidatePhoneBoardCache)
	RegisterDataUpdatedHook(invalidatePhoneBoardCache)
}

// phoneBoardCacheHit 判断能不能直接返回缓存（调用方与测试只问「热不热」的薄封装）。
//
// **`key == ""` 也要能命中**：phone.html 默认每 3 秒请求不带参数的 /phone/board，
// 那时 mapID 是空串。旧写法 `if key != "" && …` 让默认模式（也就是绝大多数时间）
// 永远穿透缓存，每 3 秒重解析三份大 JSON —— 缓存形同虚设。
// 现在只要求「有这个 key 的缓存项且未过期」。
func phoneBoardCacheHit(key string, now time.Time) bool {
	_, ok := phoneBoardCached(key, now)
	return ok
}

// phoneBoardCached 取缓存里那份（命中才 ok），顺手把它提到「最近使用」。
// 命中的判据只有一处，别在 handler 里再写一遍。
func phoneBoardCached(key string, now time.Time) (phoneBoardCacheEntry, bool) {
	phoneBoardCache.Lock()
	defer phoneBoardCache.Unlock()
	for i := range phoneBoardCache.entries {
		if phoneBoardCache.entries[i].key != key {
			continue
		}
		hit := phoneBoardCache.entries[i]
		if now.Sub(hit.at) >= phoneBoardCacheTTL {
			// 过期就地摘掉，别留着占槽：4 个槽全被过期项占住时，新 key 一来只能
			// 淘汰别人，等于 LRU 被僵尸条目污染。
			phoneBoardCache.entries = append(phoneBoardCache.entries[:i], phoneBoardCache.entries[i+1:]...)
			return phoneBoardCacheEntry{}, false
		}
		if i > 0 {
			copy(phoneBoardCache.entries[1:i+1], phoneBoardCache.entries[:i])
			phoneBoardCache.entries[0] = hit
		}
		return hit, true
	}
	return phoneBoardCacheEntry{}, false
}

// phoneBoardCachePut 写入一条并按 LRU 淘汰：同一个 key 覆盖，多出来的从末尾（最久未用）砍。
func phoneBoardCachePut(e phoneBoardCacheEntry) {
	phoneBoardCache.Lock()
	defer phoneBoardCache.Unlock()
	next := make([]phoneBoardCacheEntry, 0, phoneBoardCacheMaxKeys)
	next = append(next, e)
	for _, old := range phoneBoardCache.entries {
		if old.key == e.key || len(next) >= phoneBoardCacheMaxKeys {
			continue
		}
		next = append(next, old)
	}
	phoneBoardCache.entries = next
}

// phoneBoardFlight 是**按 key** 的单飞（singleflight）锁表。
//
// 只靠 3 秒缓存挡不住并发击穿：手机连点两下刷新、电脑和手机同时拉、或者开了多个标签页，
// 都会在缓存写入前同时 miss，于是几份 phone.BuildBoard 并行跑（每份都要解析 tasks/items/guides
// 三份大 JSON）。拿到 key 的锁之后再查一次缓存（double-checked locking）：等在门口的那些
// 请求直接吃刚建好的结果。
//
// 为什么按 key 而不是一把全局锁：以前是全局 phoneBoardBuildMu，一张图慢慢建的时候
// 别的 map 的请求全被堵在门外 —— 而它们本来毫不相干。
//
// 锁顺序固定：先 phoneBoardFlight（只保护这张表本身），再 phoneBoardCache。
// 绝不反着拿，也不会在持某个 key 的锁时去拿另一个 key 的锁。
var phoneBoardFlight struct {
	sync.Mutex
	m map[string]*phoneBoardFlightEntry
}

type phoneBoardFlightEntry struct {
	mu   sync.Mutex
	refs int // 持有者 + 排队者；归零就把表项删掉，避免被任意 ?map= 撑爆内存
}

// phoneBoardFlightBegin 拿 key 的构建权，返回释放函数（调用方必须 defer）。
func phoneBoardFlightBegin(key string) func() {
	phoneBoardFlight.Lock()
	if phoneBoardFlight.m == nil {
		phoneBoardFlight.m = map[string]*phoneBoardFlightEntry{}
	}
	e := phoneBoardFlight.m[key]
	if e == nil {
		e = &phoneBoardFlightEntry{}
		phoneBoardFlight.m[key] = e
	}
	e.refs++
	phoneBoardFlight.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		phoneBoardFlight.Lock()
		e.refs--
		if e.refs == 0 {
			delete(phoneBoardFlight.m, key)
		}
		phoneBoardFlight.Unlock()
	}
}

// phoneBoardETag 用 body 的 sha256 前 16 位十六进制（8 字节）做 ETag，两头带引号。
// 同一个 body 必然同一个 ETag —— 内容没变就 304，不重发整屏 JSON。
func phoneBoardETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

// phoneETagMatches 判断 If-None-Match 是否覆盖当前 ETag。
// 头里可能是逗号分隔的一串、可能带弱校验前缀 W/、也可能是 *。
func phoneETagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if part == "*" {
			return true
		}
		if strings.TrimPrefix(part, "W/") == etag {
			return true
		}
	}
	return false
}

// phoneWriteBoardBody 输出一份预序列化的 board：If-None-Match 命中时只回头不回 body。
//
// Cache-Control 用 no-cache 而不是 no-store：no-store 会让浏览器连 ETag 都不存，
// If-None-Match 永远发不出来，304 这条路等于白写。no-cache = 可以存，但每次必须重验证。
func phoneWriteBoardBody(w http.ResponseWriter, r *http.Request, e phoneBoardCacheEntry) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if e.etag != "" {
		w.Header().Set("ETag", e.etag)
	}
	if e.etag != "" && phoneETagMatches(r.Header.Get("If-None-Match"), e.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if len(e.body) > 0 {
		w.Write(e.body)
	}
}

// phoneBoardCachedBuild 在 key 级单飞锁里建一份、预序列化并写进缓存。
//
// 锁内**二次检查缓存**：在门口排队的那几个请求，等别人建好之后直接吃现成结果，
// 不会各自把整份 board 再建一遍。
// defer 释放是必须的 —— 构建里要解析三份大 JSON，中途 panic 也得把锁放下，
// 否则一次 panic 就让这个 key 永久卡死（Go 的 http 会 recover 单个请求，不会替你解锁）。
func phoneBoardCachedBuild(env *AppEnv, key, mapID string) phoneBoardCacheEntry {
	release := phoneBoardFlightBegin(key)
	defer release()
	if e, ok := phoneBoardCached(key, time.Now()); ok {
		return e
	}
	body, err := json.Marshal(buildPhoneBoard(env, mapID))
	if err != nil {
		// 正常走不到：phone.Board 全是基本类型和切片。真到了这一步也别把半份结果缓存下来。
		body = []byte(`{"ok":false,"error":"board 序列化失败"}`)
	}
	e := phoneBoardCacheEntry{key: key, at: time.Now(), body: body, etag: phoneBoardETag(body)}
	if err == nil {
		phoneBoardCachePut(e)
	}
	return e
}

// buildPhoneBoard 组装一屏数据。mapID 为空就用日志/最近一局识别到的图。
func buildPhoneBoard(env *AppEnv, mapID string) phone.Board {
	logs := ""
	if env != nil {
		logs = env.logsOf()
	}
	return phone.BuildBoard(logs, mapID)
}

// phoneIconSVG 是 PWA manifest 里 icons 的图形（ZIP 里不另存二进制图标）。
// 深底 + 青色圆环 + 一个 T，纯矢量、任何 DPI 都清楚；两份只差 width/height 属性。
// 内容全部落在中心 80% 的内切圆里，purpose 写 maskable 也能过安卓的裁切安全区。
const phoneIconSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="{{N}}" height="{{N}}" viewBox="0 0 512 512">` +
	`<rect width="512" height="512" rx="112" fill="#0d1114"/>` +
	`<circle cx="256" cy="262" r="156" fill="none" stroke="#5cc9f5" stroke-width="26"/>` +
	`<path d="M150 176h212v52h-80v160h-52V228h-80z" fill="#9fe4ff"/></svg>`

// phoneIcon 把模板里的 {{N}} 换成一个尺寸。只认 "192" / "512"（调用点在 handler 里写死），
// 不接任意字符串，免得变成反射式的「参数进响应体」。
func phoneIcon(size string) string {
	return strings.ReplaceAll(phoneIconSVG, "{{N}}", size)
}

// phoneAllowOrigin 是手机面板所有端点的统一来源校验（读端点也要用）。
//
// 两条判据：
//  1. Origin 有值时必须等于 http:// + r.Host。空 Origin 放行 —— 本机脚本、curl、
//     Go 测试、以及部分安卓 WebView 的同源 fetch 都不带这个头。
//  2. Sec-Fetch-Site: cross-site 一律拒。现代浏览器一定会带这个头，而且它在
//     **GET 上也会带**：DNS rebinding / 恶意页面用 <img>/fetch 读本机数据时，
//     Origin 可能缺失（no-cors 的简单 GET），只靠 Origin 会漏。所以读端点同样要过这一关。
//
// 别在这里加「本机 IP 白名单」：手机就是通过局域网 IP 访问的，加白名单等于把手机挡在外面。
func phoneAllowOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		return false
	}
	return true
}

// phoneWriteJSONError 统一输出 JSON 错误体（405 / 403 等）。
// 以前是先设 JSON 头再调 http.Error，结果响应体是纯文本、头却写着 JSON —— 手机端
// resp.json() 直接抛异常，只能看到「请求失败」而看不到原因。
func phoneWriteJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{OK: false, Error: msg})
}

// phoneMethodNotAllowed 是三个写端点遇到非 POST 时的统一回包。
func phoneMethodNotAllowed(w http.ResponseWriter) {
	phoneWriteJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
}

// phoneRejectCrossOrigin 是 phoneAllowOrigin 判否时的统一回包。
func phoneRejectCrossOrigin(w http.ResponseWriter) {
	phoneWriteJSONError(w, http.StatusForbidden, "Cross-site request blocked")
}

// phoneClampQuery 给搜索词做长度限制：先把首尾空白去掉，超过 maxRunes 个 rune 就截断。
// 不截断的话，一个超长 q 会被原样回显进响应，还会让 catalog.NormName 对每个别名做一次长串搜索。
func phoneClampQuery(q string, maxRunes int) string {
	q = strings.TrimSpace(q)
	if maxRunes <= 0 {
		return q
	}
	rs := []rune(q)
	if len(rs) <= maxRunes {
		return q
	}
	return string(rs[:maxRunes])
}

// phoneFindLimit 解析 /phone/find 的 limit：默认 20，最大 50，非法值按默认。
func phoneFindLimit(raw string) int {
	const def, max = 20, 50
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

// phoneLootDeleteMatch 判一条清单记录是否属于这次 del。
//
// 名字非空时按名字匹配（ID+Name 精确命中自然包含在内，同名的重复条目也一起删）；
// 只给了 ID 才退化成按 ID 删。以前 handler 里是 `if !removed && … { continue }`，
// 只删第一条 —— 同一件东西点两次 +1 会留下两条，删一次只少一条，手机上看着像没删掉。
func phoneLootDeleteMatch(it phone.LootSaved, id, name string) bool {
	if name != "" {
		return it.Name == name
	}
	return id != "" && it.ID == id
}

// phoneMapFloor / phoneMapExtract / phoneMapTask / phoneMapPosition / phoneMapReply
// 是 GET /phone/map 的回包形状（清单 54：手机端局域网只读实时地图）。
// 字段刻意只带展示所需的数据：不含 Folder / Logs / 截图文件名等本机路径信息。
type phoneMapFloor struct {
	Name     string `json:"name"`
	Image    string `json:"image"`
	Svg      string `json:"svg,omitempty"`
	Key      string `json:"key"`
	Group    string `json:"group"`
	SvgGroup string `json:"svgGroup,omitempty"`
	FloorKey string `json:"floorKey"`
}

type phoneMapExtract struct {
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	U       float64  `json:"u"`
	V       float64  `json:"v"`
	Faction string   `json:"faction"`
	Need    []string `json:"need,omitempty"`
}

type phoneMapTask struct {
	TaskID string  `json:"taskId,omitempty"`
	Name   string  `json:"name"`
	Desc   string  `json:"desc,omitempty"`
	U      float64 `json:"u"`
	V      float64 `json:"v"`
	Floor  string  `json:"floor"`
}

type phoneMapPosition struct {
	U     float64 `json:"u"`
	V     float64 `json:"v"`
	Angle float64 `json:"angle"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Z     float64 `json:"z"`
	Out   bool    `json:"out,omitempty"`
}

type phoneMapReply struct {
	HasMap     bool              `json:"hasMap"`
	MapID      string            `json:"mapId,omitempty"`
	MapName    string            `json:"mapName,omitempty"`
	Raid       string            `json:"raid,omitempty"`
	Side       string            `json:"side,omitempty"`
	Phase      string            `json:"phase,omitempty"`
	InRaid     bool              `json:"inRaid"`
	Previous   bool              `json:"previous,omitempty"`
	Message    string            `json:"message,omitempty"`
	Image      string            `json:"image,omitempty"`
	FloorKey   string            `json:"floorKey,omitempty"`
	FloorName  string            `json:"floorName,omitempty"`
	FloorImage string            `json:"floorImage,omitempty"`
	FloorSvg   string            `json:"floorSvg,omitempty"`
	Position   *phoneMapPosition `json:"position,omitempty"`
	ShotAt     int64             `json:"shotAt"`
	Floors     []phoneMapFloor   `json:"floors"`
	Extracts   []phoneMapExtract `json:"extracts"`
	Tasks      []phoneMapTask    `json:"tasks"`
}

// buildPhoneMap 组装手机端只读实时地图的一屏数据。
//
// **纯只读**：不写盘、不调 StabilizeFloor / UpdateLatestShot / SetActive / RememberMap。
// 地图识别顺序与 /position 一致：日志识别 → 手动选图 → 上一局记忆（previous，不采样位置）。
func buildPhoneMap(env *AppEnv) phoneMapReply {
	reply := phoneMapReply{Floors: []phoneMapFloor{}, Extracts: []phoneMapExtract{}, Tasks: []phoneMapTask{}}
	var active mapstate.Raid
	if logs := env.logsOf(); logs != "" {
		if found, err := mapstate.DetectRaid(logs); err == nil {
			active = found
		}
	}
	manual := mapstate.DefaultManager.PickedMap(active.Raid)
	if manual != "" {
		active.ID = manual
	}
	previous := false
	if active.ID == "" && manual == "" {
		if lastID, _ := mapstate.DefaultManager.RememberedMap(); lastID != "" {
			if _, ok := mapstate.Maps()[lastID]; ok {
				active.ID, previous = lastID, true
			}
		}
	}
	reply.Raid, reply.Side, reply.Phase = active.Raid, active.Side, active.Phase
	reply.InRaid = active.ID != "" && active.Phase == mapstate.PhaseRaid
	m, supported := mapstate.Maps()[active.ID]
	if active.ID == "" || !supported {
		if active.ID == "" {
			reply.Message = "还没有识别到本局地图（没有游戏日志或还没进战局）"
		} else {
			reply.Message = "这张地图当前不可用"
		}
		return reply
	}
	reply.HasMap = true
	reply.MapID = active.ID
	reply.Previous = previous
	reply.MapName = m.Title
	if reply.MapName == "" {
		reply.MapName = m.Name
	}
	reply.Image = m.Image

	// 实时采样位置：上一局兜底不做实时扫描（那不是本局的坐标）。
	var position *mapstate.Position
	var shotAt time.Time
	if !previous {
		if pos, at, err := mapstate.LatestWithTime(env.folderOf(), m, active.Since); err == nil && pos != nil {
			position, shotAt = pos, at
			reply.Position = &phoneMapPosition{
				U: pos.U, V: pos.V, Angle: pos.Angle,
				X: pos.X, Y: pos.Y, Z: pos.Z,
				Out: pos.U < 0 || pos.U > 1 || pos.V < 0 || pos.V > 1,
			}
			reply.ShotAt = mapstate.UnixMilli(shotAt)
		}
	}
	if previous {
		reply.Message = "上一局的地图（本局还没开始，暂无实时位置）"
	}

	// 楼层：手动锁层优先；否则用无状态 FloorAt 按 (y, x, z) 判层（不写稳定器状态）。
	floorProj := m.Projection
	manualFloor := mapstate.DefaultManager.ResolveManualFloor(active.ID)
	if manualFloor != "" {
		if f, ok := m.FloorByKey(manualFloor); ok {
			floorProj = f
		} else {
			manualFloor = ""
		}
	}
	if manualFloor == "" && position != nil {
		floorProj = m.FloorAt(position.Y, position.X, position.Z)
	}
	reply.FloorKey = mapstate.FloorKey(floorProj)
	reply.FloorName = floorProj.Name
	reply.FloorImage = floorProj.Image
	if reply.FloorImage == "" {
		reply.FloorImage = m.Image
	}
	reply.FloorSvg = floorProj.Svg
	if reply.FloorSvg == "" {
		reply.FloorSvg = m.Svg
	}
	for _, f := range m.Floors {
		merged := m.Merge(f)
		name := f.Name
		if name == "" {
			name = merged.Name
		}
		reply.Floors = append(reply.Floors, phoneMapFloor{
			Name:     name,
			Image:    merged.Image,
			Svg:      merged.Svg,
			Key:      f.Key,
			Group:    f.Group,
			SvgGroup: f.SvgGroup,
			FloorKey: mapstate.FloorKey(merged),
		})
	}

	// 撤离点：该图全部出口（前端按当前楼层的 image 过滤）。
	if raw := loadLayerFile(appDir(), "extracts.json"); len(raw) > 0 {
		var all map[string][]struct {
			Name    string   `json:"name"`
			Image   string   `json:"image"`
			U       float64  `json:"u"`
			V       float64  `json:"v"`
			Faction string   `json:"faction"`
			Need    []string `json:"need"`
		}
		if json.Unmarshal(raw, &all) == nil {
			for _, e := range all[active.ID] {
				facet := strings.ToLower(strings.TrimSpace(e.Faction))
				switch facet {
				case "pmc", "scav", "shared":
				default:
					facet = "pmc"
				}
				need := make([]string, 0, len(e.Need))
				for _, n := range e.Need {
					if s := strings.TrimSpace(n); s != "" {
						need = append(need, s)
					}
				}
				reply.Extracts = append(reply.Extracts, phoneMapExtract{
					Name: e.Name, Image: e.Image, U: e.U, V: e.V, Faction: facet, Need: need,
				})
			}
		}
	}

	// 进行中任务点：task-points.json 为主，没有点位的任务退回 tasks.json 的 zone 中心。
	reply.Tasks = phoneMapTaskPoints(active.ID)
	return reply
}

// phoneMapTaskPoints 收集当前地图上的进行中任务点（轻量只读）。
func phoneMapTaskPoints(mapID string) []phoneMapTask {
	out := []phoneMapTask{}
	state := quest.LoadTaskState()
	if len(state.IDs) == 0 {
		return out
	}
	active := make(map[string]bool, len(state.IDs))
	for _, id := range state.IDs {
		active[id] = true
	}
	for _, id := range state.Done {
		delete(active, id)
	}
	if len(active) == 0 {
		return out
	}
	names := map[string]string{}
	tf := phone.ParseTasks()
	if tf != nil {
		for _, task := range tf.Tasks {
			names[task.ID] = task.Name
		}
	}
	tp := quest.LoadTaskPoints()
	if tp != nil {
		for id, name := range tp.Tasks {
			if names[id] == "" {
				names[id] = name
			}
		}
	}
	seen := map[string]bool{}
	add := func(rec phoneMapTask) {
		key := rec.TaskID + "|" + rec.Floor + "|" + strconv.FormatFloat(rec.U, 'f', 3, 64) + "," + strconv.FormatFloat(rec.V, 'f', 3, 64)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, rec)
	}
	taskHasPoint := map[string]bool{}
	if tp != nil {
		for _, p := range tp.PointsOn(mapID) {
			if p == nil || !active[p.Task] {
				continue
			}
			name := names[p.Task]
			if name == "" {
				name = p.Desc
			}
			if name == "" {
				name = p.Task
			}
			add(phoneMapTask{TaskID: p.Task, Name: name, Desc: p.Desc, U: p.U, V: p.V, Floor: p.Floor})
			taskHasPoint[p.Task] = true
		}
	}
	if tf != nil {
		for _, task := range tf.Tasks {
			if !active[task.ID] || taskHasPoint[task.ID] {
				continue
			}
			for _, obj := range task.Objectives {
				for _, z := range obj.Zones {
					if z.Map != mapID {
						continue
					}
					u, v := z.C[0], z.C[1]
					if u == 0 && v == 0 && len(z.Poly) > 0 {
						var su, sv float64
						for _, pt := range z.Poly {
							su += pt[0]
							sv += pt[1]
						}
						u, v = su/float64(len(z.Poly)), sv/float64(len(z.Poly))
					}
					add(phoneMapTask{TaskID: task.ID, Name: task.Name, Desc: obj.Desc, U: u, V: v, Floor: z.Floor})
				}
			}
		}
	}
	return out
}

func RegisterPhoneRoutes(mux *http.ServeMux, env *AppEnv) {
	mux.HandleFunc("/phone/", func(w http.ResponseWriter, r *http.Request) {
		// 清单文件必须和页面同源同目录：手机「添加到主屏幕」后按 standalone 打开，
		// 就没有地址栏那一条了。
		if r.URL.Path == "/phone/manifest.webmanifest" {
			page, err := readWebAsset("manifest.webmanifest")
			if err != nil {
				http.Error(w, "manifest 缺失", 500)
				return
			}
			w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(page)
			return
		}
		// PWA 图标：manifest 的相对 icons（./icon-192.svg / ./icon-512.svg）解析到这里。
		// 这两条必须 200，否则手机「添加到主屏幕」拿不到图标，manifest 形同没写。
		if r.URL.Path == "/phone/icon-192.svg" || r.URL.Path == "/phone/icon-512.svg" {
			size := "192"
			if strings.HasSuffix(r.URL.Path, "-512.svg") {
				size = "512"
			}
			w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			w.Write([]byte(phoneIcon(size)))
			return
		}
		if r.URL.Path != "/phone/" {
			http.NotFound(w, r)
			return
		}
		page, err := readWebAsset("phone.html")
		if err != nil {
			http.Error(w, "phone.html 缺失", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})

	mux.HandleFunc("/phone", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "phone/", http.StatusFound)
	})

	mux.HandleFunc("/phone/board", func(w http.ResponseWriter, r *http.Request) {
		// 读端点也要过来源校验：恶意页面用 no-cors GET 就能把本机面板的数据读走。
		if !phoneAllowOrigin(r) {
			phoneRejectCrossOrigin(w)
			return
		}
		mapID := strings.TrimSpace(r.URL.Query().Get("map"))
		key := mapID
		if e, ok := phoneBoardCached(key, time.Now()); ok {
			phoneWriteBoardBody(w, r, e)
			return
		}
		phoneWriteBoardBody(w, r, phoneBoardCachedBuild(env, key, mapID))
	})

	// 手机端局域网只读实时地图（清单 54）：GET /phone/map。
	// 只读聚合：不写盘、不改任何内存状态，响应里不带本机目录路径。
	mux.HandleFunc("/phone/map", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if !phoneAllowOrigin(r) {
			phoneRejectCrossOrigin(w)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			phoneMethodNotAllowed(w)
			return
		}
		reply := buildPhoneMap(env)
		if r.Method == http.MethodHead {
			return
		}
		json.NewEncoder(w).Encode(reply)
	})

	// 「抓一张」：按一次游戏截图键 → OCR → 判留不留。整条链路在电脑上跑，手机只拿结果。
	mux.HandleFunc("/phone/snap", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if !phoneAllowOrigin(r) {
			phoneRejectCrossOrigin(w)
			return
		}
		if r.Method != http.MethodPost {
			phoneMethodNotAllowed(w)
			return
		}
		// 传 r.Context()：页面关了 / 请求被取消时，等新截图和 OCR 都要立刻退出，
		// 而不是让一个已经没人要的抓图占着「正在识别上一张」的锁。
		path, rows, err := phone.SnapCtx(r.Context(), env.folderOf())
		if err != nil {
			json.NewEncoder(w).Encode(phone.SnapReply{OK: false, Error: err.Error(), At: time.Now().Unix()})
			return
		}
		var raidID string
		if active, err := mapstate.DetectRaid(env.logsOf()); err == nil {
			raidID = active.Raid
		}
		reply := phone.IngestRows(raidID, rows, phone.ParseTasks(), quest.LoadTaskState())
		reply.File = path[strings.LastIndexAny(path, `\/`)+1:]
		if reply.Total == 0 && reply.Rows > 0 {
			reply.Error = "这张图上没有物品名：背包格子只显示图标。抓图请在能看到名字的界面用（改装、交易、查看物品），平时直接点清单里的「＋1」。"
		}
		// 抓一张会往清单里加东西，下一屏必须是新的。
		invalidatePhoneBoardCache()
		json.NewEncoder(w).Encode(reply)
	})

	// 手动记账：已在清单里点 +1 / 删掉 / 清空 / 勾「已带上」。
	mux.HandleFunc("/phone/loot", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		// 来源校验放在 GET 分支之前：cross-site 的读请求也要拦。
		if !phoneAllowOrigin(r) {
			phoneRejectCrossOrigin(w)
			return
		}
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(phone.LoadLoot())
			return
		}
		if r.Method != http.MethodPost {
			phoneMethodNotAllowed(w)
			return
		}
		var body struct {
			Action string `json:"action"`
			ID     string `json:"id"`
			Name   string `json:"name"`
			Count  int    `json:"count"`
			TaskID string `json:"taskId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<14)).Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		// 全部写动作（add / del / clear / pack / unpack）都走 phone.UpdateLoot：
		// 持同一把锁完成「读最新 → 改 → 写盘 → 更新缓存」。以前这里是
		// LoadLoot() 拿一份快照、改完 SaveLoot()，手机连点两下 +1
		// 或者「抓一张」同时在跑时，后写的那次会把前一次的改动整份盖掉。
		data, err := phone.UpdateLoot(func(data *phone.LootFile) error {
			if data.Packed == nil {
				data.Packed = map[string][]string{}
			}
			switch body.Action {
			case "add":
				if body.Name == "" {
					return phone.BadRequest("缺少 name")
				}
				n := body.Count
				if n <= 0 {
					n = 1
				}
				found := false
				for i := range data.Items {
					if data.Items[i].ID == body.ID && data.Items[i].Name == body.Name {
						data.Items[i].Count += n
						data.Items[i].At = time.Now().Unix()
						found = true
						break
					}
				}
				if !found {
					data.Items = append(data.Items, phone.LootSaved{ID: body.ID, Name: body.Name, Count: n, At: time.Now().Unix()})
				}
			case "del":
				// 删**所有**匹配的条目，不只是第一条。手机上手点是「这件不要了」，
				// 留下同名的第二条会让用户以为删除没生效，再点一次还删不掉。
				out := data.Items[:0]
				for _, it := range data.Items {
					if phoneLootDeleteMatch(it, body.ID, body.Name) {
						continue
					}
					out = append(out, it)
				}
				data.Items = out
			case "clear":
				data.Items = []phone.LootSaved{}
				data.Baseline = false
			case "pack", "unpack":
				if body.TaskID == "" || body.Name == "" {
					return phone.BadRequest("缺少 taskId/name")
				}
				list := data.Packed[body.TaskID]
				next := make([]string, 0, len(list)+1)
				hit := false
				for _, n := range list {
					if n == body.Name {
						hit = true
						if body.Action == "unpack" {
							continue
						}
					}
					next = append(next, n)
				}
				if body.Action == "pack" && !hit {
					next = append(next, body.Name)
				}
				data.Packed[body.TaskID] = next
			default:
				return phone.BadRequest("未知 action")
			}
			return nil
		})
		if err != nil {
			var bad phone.BadRequest
			if errors.As(err, &bad) {
				http.Error(w, string(bad), 400)
				return
			}
			http.Error(w, "保存失败: "+err.Error(), 500)
			return
		}
		invalidatePhoneBoardCache()
		json.NewEncoder(w).Encode(data)
	})

	mux.HandleFunc("/phone/find", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if !phoneAllowOrigin(r) {
			phoneRejectCrossOrigin(w)
			return
		}
		// q 限长：超长搜索词会原样进响应，还会拖慢逐别名匹配。
		q := phoneClampQuery(r.URL.Query().Get("q"), 100)
		rows := phone.FindItems(phone.ParseTasks(), quest.LoadTaskState(), q, phoneFindLimit(r.URL.Query().Get("limit")))
		if rows == nil {
			rows = []phone.LootRow{}
		}
		json.NewEncoder(w).Encode(struct {
			Query string          `json:"q"`
			Rows  []phone.LootRow `json:"rows"`
		}{q, rows})
	})

	// 在手机上打开面板：靠无线调试（adb）把 URL 直接推到手机浏览器，
	// 顺便点亮屏幕、让屏幕别自动灭。电脑和手机都不用动手点。
	mux.HandleFunc("/phone/open", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if !phoneAllowOrigin(r) {
			phoneRejectCrossOrigin(w)
			return
		}
		if r.Method != http.MethodPost {
			phoneMethodNotAllowed(w)
			return
		}
		url := phone.PanelURL()
		if url == "" {
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "没有可用的局域网地址（手机端地址还没算出来）"})
			return
		}
		out, err := phone.OpenOnDevice(url)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error(), "output": out, "url": url})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": url, "output": out})
	})
}
